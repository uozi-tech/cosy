package queue

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bsm/redislock"
	goredis "github.com/redis/go-redis/v9"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/redis"
)

// mainService(m) -> redisList(1) -> microService(n)
// mainService(m) <- redisList(1) <- microService(n)

type Direction int8

const (
	LeftToRight Direction = iota
	RightToLeft
)

// MaxAttempts is how often a message is taken from the queue without success
// before it is moved to the dead letters.
const MaxAttempts = 5

// retryBackoff is how long a subscription waits after the first failed attempt
// to decode a message. It doubles with every further one.
var retryBackoff = time.Second

type Queue[T any] struct {
	name      string
	direction Direction // left-to-right or right-to-left
	listName  string
	// lockMu guards lock: Lock and Unlock may be called from several goroutines
	lockMu sync.Mutex
	lock   *redislock.Lock
}

// New create a new queue
func New[T any](name string, direction Direction) *Queue[T] {
	listName := name + "__left"
	if direction == RightToLeft {
		listName = name + "__right"
	}
	return &Queue[T]{
		name:      name,
		direction: direction,
		listName:  listName,
	}
}

// produce is a function to send data string to the queue
func (q *Queue[T]) produce(dataStr string) (err error) {
	if err = q.enqueue(dataStr); err != nil {
		return err
	}

	// Publish notification that new data is available
	_ = q.notify()

	return nil
}

// notify wakes the subscriptions of all consumers
func (q *Queue[T]) notify() error {
	return redis.Publish("queue_notify:"+q.listName, "new_task")
}

// enqueue adds a message behind all others
func (q *Queue[T]) enqueue(dataStr string) error {
	if q.direction == LeftToRight {
		return redis.LPush(q.listName, dataStr)
	}
	return redis.RPush(q.listName, dataStr)
}

// putBack returns a message to where consume took it from
func (q *Queue[T]) putBack(dataStr string) error {
	if q.direction == LeftToRight {
		return redis.RPush(q.listName, dataStr)
	}
	return redis.LPush(q.listName, dataStr)
}

// A message that could not be decoded carries its state behind the JSON, as
// white space, so consumers of any version read it like the original: a space
// for each attempt, then the time of the next one in binary, as Unix
// milliseconds, with a tab for 0 and a line feed for 1.
const stateChars = " \t\n"

var (
	encodeTime = strings.NewReplacer("0", "\t", "1", "\n")
	decodeTime = strings.NewReplacer("\t", "0", "\n", "1")
)

// parseState splits a message into the JSON, the number of failed attempts and
// how long to wait before the next one, 0 if it is due.
func parseState(dataStr string) (payload string, attempts int, wait time.Duration) {
	payload = strings.TrimRight(dataStr, stateChars)
	state := dataStr[len(payload):]
	attempts = strings.Count(state, " ")

	next, err := strconv.ParseInt(decodeTime.Replace(strings.TrimLeft(state, " ")), 2, 64)
	if err != nil {
		return payload, attempts, 0
	}
	// More than the longest backoff means that the clocks differ
	wait = time.Until(time.UnixMilli(next))
	if wait < 0 || wait > backoff(MaxAttempts-1) {
		wait = 0
	}
	return payload, attempts, wait
}

// backoff returns how long to wait after the given number of failed attempts
func backoff(attempts int) time.Duration {
	return retryBackoff << (attempts - 1)
}

// reject handles a message that could not be decoded. It goes to the end of the
// queue, as another consumer may be able to decode it, and after MaxAttempts to
// the dead letters. The result is the message in the queue, empty if it is not
// there anymore.
func (q *Queue[T]) reject(dataStr string, cause error) (requeued string, err error) {
	payload, attempts, _ := parseState(dataStr)
	attempts++
	if attempts >= MaxAttempts {
		logger.Errorf("queue %s: message moved to the dead letters after %d attempts: %v", q.listName, attempts, cause)
		return "", redis.RPush(q.deadListName(), payload)
	}
	next := time.Now().Add(backoff(attempts)).UnixMilli()
	requeued = payload + strings.Repeat(" ", attempts) + encodeTime.Replace(strconv.FormatInt(next, 2))
	return requeued, q.enqueue(requeued)
}

func (q *Queue[T]) deadListName() string {
	return q.listName + "__dead"
}

// consume retrieves and removes the first element from the queue based on the specified direction.
// It returns the data as a string and an error if any.
func (q *Queue[T]) consume() (dataStr string, err error) {
	if q.direction == LeftToRight {
		dataStr, err = redis.RPop(q.listName)
	} else {
		dataStr, err = redis.LPop(q.listName)
	}
	return
}

// Lock acquire a lock for the queue
func (q *Queue[T]) Lock() error {
	return q.LockContext(context.Background())
}

// LockContext acquires a lock for the queue, giving up as soon as ctx is done.
// The lock may be held by another consumer, or left behind by a crashed one
// until its TTL expires, so waiting for it can take up to a minute.
func (q *Queue[T]) LockContext(ctx context.Context) error {
	lock, err := redis.ObtainLockContext(ctx, "queue_lock:"+q.listName, 1*time.Minute, &redislock.Options{
		RetryStrategy: redislock.ExponentialBackoff(20*time.Millisecond, 40*time.Millisecond),
	})

	if err != nil {
		return err
	}
	q.lockMu.Lock()
	q.lock = lock
	q.lockMu.Unlock()
	return nil
}

// Unlock releases the lock associated with the queue.
// If no lock is held, it returns nil.
func (q *Queue[T]) Unlock() error {
	// Forget the lock before releasing it: once it is released another
	// goroutine may obtain a new one, which must not be overwritten with nil
	q.lockMu.Lock()
	lock := q.lock
	q.lock = nil
	q.lockMu.Unlock()

	if lock == nil {
		return nil
	}
	err := lock.Release(context.Background())
	if err != nil {
		// Keep the lock so the release can be retried, unless a new one was
		// obtained in the meantime
		q.lockMu.Lock()
		if q.lock == nil {
			q.lock = lock
		}
		q.lockMu.Unlock()
		return err
	}
	return nil
}

// Produce send data to the queue
func (q *Queue[T]) Produce(data *T) error {
	bytes, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return q.produce(string(bytes))
}

// Consume receive data from the queue with retry mechanism: a message that
// cannot be decoded returns an error and stays in the queue, up to MaxAttempts
// times. See DeadLetters for what happens then.
func (q *Queue[T]) Consume(data *T) error {
	dataStr, err := q.consume()
	if err != nil {
		return err
	}

	err = json.Unmarshal([]byte(dataStr), data)
	if err != nil {
		requeued, rejectErr := q.reject(dataStr, err)
		if rejectErr != nil {
			return errors.Join(err, rejectErr)
		}
		if requeued != "" {
			_ = q.notify()
		}
		return err
	}
	return nil
}

// DeadLetters returns the messages that were given up on, as raw JSON, the
// oldest first.
func (q *Queue[T]) DeadLetters() ([]string, error) {
	return redis.GetList(q.deadListName())
}

// RetryDeadLetters moves the dead letters back into the queue, where they get
// MaxAttempts new attempts, and returns how many there were.
func (q *Queue[T]) RetryDeadLetters() (count int64, err error) {
	// A consumer may be giving up on them again already, so do not wait for
	// the list to become empty
	total, err := redis.LLen(q.deadListName())
	if err != nil {
		return 0, err
	}
	for ; count < total; count++ {
		dataStr, err := redis.LPop(q.deadListName())
		if errors.Is(err, goredis.Nil) {
			break
		}
		if err != nil {
			return count, err
		}
		if err = q.produce(dataStr); err != nil {
			return count, errors.Join(err, redis.LPush(q.deadListName(), dataStr))
		}
	}
	return count, nil
}

// Len retrieve the queue len
func (q *Queue[T]) Len() (result int64) {
	result, _ = redis.LLen(q.listName)
	return
}

// Subscribe creates a subscription to receive new task notifications
// Returns a channel that will receive task data whenever new tasks are added
//
// Once ctx is done the channel is closed. A task that was not received by then
// is back in the queue before that happens.
func (q *Queue[T]) Subscribe(ctx context.Context) (<-chan T, error) {
	taskChan := make(chan T)

	// Subscribe before draining, so a task produced while the backlog is being
	// drained still triggers a notification
	pubsub := redis.Subscribe("queue_notify:" + q.listName)

	// A single goroutine owns taskChan: it is the only sender and closes it
	go func() {
		defer pubsub.Close()
		defer close(taskChan)
		defer func() {
			// What is left is up to the other consumers
			if q.Len() > 0 {
				_ = q.notify()
			}
		}()

		notifications := pubsub.Channel()
		failed := make(map[string]struct{})
		for {
			// Set while there are tasks left that this consumer cannot decode
			var retry <-chan time.Time
			if delay := q.deliver(ctx, taskChan, failed); delay > 0 {
				retry = time.After(delay)
			}

			select {
			case <-ctx.Done():
				return
			case <-notifications:
			case <-retry:
				// Wake all consumers, another one may be able to decode them
				if q.notify() != nil {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-notifications:
				}
			}
		}
	}()

	return taskChan, nil
}

// deliver sends the queued tasks to taskChan until the queue is empty, or holds
// nothing but tasks that cannot be decoded. It returns how long to wait before
// trying the next one of those again, 0 if there are none.
//
// failed holds the messages this consumer could not decode. It leaves them in
// the queue until their backoff is over, however often they come up.
func (q *Queue[T]) deliver(ctx context.Context, taskChan chan<- T, failed map[string]struct{}) (delay time.Duration) {
	// Other consumers may have taken those that are due
	maps.DeleteFunc(failed, func(dataStr string, _ struct{}) bool {
		_, _, wait := parseState(dataStr)
		return wait == 0
	})

	var rejected int64 // they are at the end of the queue
	for ctx.Err() == nil {
		length, err := redis.LLen(q.listName)
		if err == nil && length <= rejected {
			return delay
		}

		var dataStr string
		if err == nil {
			dataStr, err = q.consumeLocked(ctx)
		}
		if errors.Is(err, goredis.Nil) {
			// Another consumer was faster
			continue
		}
		if err != nil {
			// Redis is not available or the lock is taken. Notifications may
			// get lost meanwhile, so do not wait for the next one
			select {
			case <-ctx.Done():
			case <-time.After(retryBackoff):
			}
			continue
		}

		var task T
		_, _, wait := parseState(dataStr)
		_, known := failed[dataStr]
		skip := known && wait > 0
		if !skip {
			err = json.Unmarshal([]byte(dataStr), &task)
		}
		if skip || err != nil {
			requeued := dataStr
			if wait > 0 {
				// Only an attempt that is due counts, or many consumers
				// would use them up at once
				err = q.enqueue(dataStr)
			} else {
				requeued, err = q.reject(dataStr, err)
			}
			if err != nil {
				logger.Errorf("queue %s: lost a message that cannot be decoded: %v", q.listName, err)
			} else if requeued != "" {
				failed[requeued] = struct{}{}
				rejected++
				_, _, wait = parseState(requeued)
				wait = max(wait, time.Millisecond)
				if delay == 0 || wait < delay {
					delay = wait
				}
			}
			continue
		}

		select {
		case taskChan <- task:
		case <-ctx.Done():
			if err = q.putBack(dataStr); err != nil {
				logger.Errorf("queue %s: lost a message on cancellation: %v", q.listName, err)
			}
		}
	}
	return 0
}

// consumeLocked takes a message while holding the lock of the queue, so that
// whoever holds it can keep the subscriptions away from the queue. The lock is
// not held any longer than that: handing over the task can take any time.
func (q *Queue[T]) consumeLocked(ctx context.Context) (string, error) {
	if err := q.LockContext(ctx); err != nil {
		return "", err
	}
	defer func() { _ = q.Unlock() }()
	return q.consume()
}

// Clean completely empties the queue, including the dead letters
func (q *Queue[T]) Clean() error {
	return redis.Del(q.listName, q.deadListName())
}
