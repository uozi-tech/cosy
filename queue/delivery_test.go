package queue

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/cuid2"
	"github.com/uozi-tech/cosy/redis"
	"github.com/uozi-tech/cosy/settings"
)

var directions = map[string]Direction{"left to right": LeftToRight, "right to left": RightToLeft}

// newTestQueue returns an empty queue that nothing else uses.
func newTestQueue[T any](t *testing.T, direction Direction) *Queue[T] {
	settings.Init("../app.ini")
	redis.Init()
	q := New[T]("test_"+cuid2.Generate(), direction)
	t.Cleanup(func() { assert.NoError(t, q.Clean()) })
	return q
}

func receive[T any](t *testing.T, tasks <-chan T) T {
	t.Helper()
	select {
	case task, ok := <-tasks:
		require.True(t, ok, "the subscription is closed")
		return task
	case <-time.After(3 * time.Second):
		require.Fail(t, "timed out waiting for a task")
		panic("unreachable")
	}
}

func waitClosed[T any](t *testing.T, tasks <-chan T) {
	t.Helper()
	select {
	case _, ok := <-tasks:
		require.False(t, ok, "no task is delivered after the cancellation")
	case <-time.After(3 * time.Second):
		require.Fail(t, "timed out waiting for the subscription to close")
	}
}

func deadLetters[T any](t *testing.T, q *Queue[T]) []string {
	t.Helper()
	list, err := q.DeadLetters()
	require.NoError(t, err)
	return list
}

// A message that cannot be decoded is tried a few times and then set aside,
// unchanged, instead of going round forever.
func TestConsumePoisonMessage(t *testing.T) {
	for name, direction := range directions {
		t.Run(name, func(t *testing.T) {
			q := newTestQueue[int](t, direction)
			require.NoError(t, q.produce(`"not a number"`))
			good := 1
			require.NoError(t, q.Produce(&good))

			var got []int
			failures := 0
			for range 20 {
				if q.Len() == 0 {
					break
				}
				var data int
				if err := q.Consume(&data); err != nil {
					failures++
				} else {
					got = append(got, data)
				}
			}
			assert.Equal(t, int64(0), q.Len(), "the message left the queue")
			assert.Equal(t, MaxAttempts, failures)
			assert.Equal(t, []int{1}, got)
			assert.Equal(t, []string{`"not a number"`}, deadLetters(t, q))
		})
	}
}

func TestSubscribePoisonMessage(t *testing.T) {
	setRetryBackoff(t, 10*time.Millisecond)
	q := newTestQueue[int](t, LeftToRight)
	require.NoError(t, q.produce("{broken"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tasks, err := q.Subscribe(ctx)
	require.NoError(t, err)

	// It does not get in the way of the others
	for i := range 3 {
		require.NoError(t, q.Produce(&i))
		assert.Equal(t, i, receive(t, tasks))
	}
	assert.Eventually(t, func() bool { return len(deadLetters(t, q)) == 1 }, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{"{broken"}, deadLetters(t, q))
	assert.Equal(t, int64(0), q.Len())

	cancel()
	waitClosed(t, tasks)
}

// setRetryBackoff changes the backoff. Call it before the subscriptions start,
// they have to be closed at the end of the test.
func setRetryBackoff(t *testing.T, backoff time.Duration) {
	previous := retryBackoff
	retryBackoff = backoff
	t.Cleanup(func() { retryBackoff = previous })
}

// Other messages keep the subscription busy, which must not bring the attempts
// forward, and the rejected message must not hold up the others.
func TestSubscribeBackoffWhileBusy(t *testing.T) {
	setRetryBackoff(t, 50*time.Millisecond)
	q := newTestQueue[int](t, LeftToRight)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tasks, err := q.Subscribe(ctx)
	require.NoError(t, err)

	started := time.Now()
	require.NoError(t, q.produce(`"text"`))
	sent := 0
	for len(deadLetters(t, q)) == 0 {
		require.Less(t, time.Since(started), 10*time.Second)
		require.NoError(t, q.Produce(&sent))
		require.Equal(t, sent, receive(t, tasks), "the others arrive, in order")
		sent++
		time.Sleep(5 * time.Millisecond)
	}
	assert.GreaterOrEqual(t, time.Since(started), 750*time.Millisecond, "50 + 100 + 200 + 400 ms")
	assert.Greater(t, sent, 30)
	assert.Equal(t, []string{`"text"`}, deadLetters(t, q))

	cancel()
	waitClosed(t, tasks)
}

// During a rollout there may be more outdated consumers than attempts. They
// must not use them up before the new one gets its turn.
func TestSubscribeManyOutdatedConsumers(t *testing.T) {
	q := newTestQueue[int](t, LeftToRight)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range MaxAttempts + 2 {
		outdated, err := New[int](q.name, LeftToRight).Subscribe(ctx)
		require.NoError(t, err)
		defer waitClosed(t, outdated)
	}
	defer cancel()
	require.NoError(t, q.produce(`"text"`))
	for range 50 {
		require.NoError(t, q.notify())
		time.Sleep(10 * time.Millisecond)
	}
	assert.Empty(t, deadLetters(t, q))

	updated, err := New[string](q.name, LeftToRight).Subscribe(ctx)
	require.NoError(t, err)
	assert.Equal(t, "text", receive(t, updated))
	cancel()
	waitClosed(t, updated)
}

// Without other work the attempts are spread out, and a consumer that was idle
// gets its chance at the message as well.
func TestSubscribeBackoff(t *testing.T) {
	setRetryBackoff(t, 100*time.Millisecond)
	q := newTestQueue[int](t, LeftToRight)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	numbers, err := q.Subscribe(ctx)
	require.NoError(t, err)
	started := time.Now()
	require.NoError(t, q.produce(`"text"`))
	require.Eventually(t, func() bool { return len(deadLetters(t, q)) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.GreaterOrEqual(t, time.Since(started), 1500*time.Millisecond, "100 + 200 + 400 + 800 ms")

	texts, err := New[string](q.name, LeftToRight).Subscribe(ctx)
	require.NoError(t, err)
	count, err := q.RetryDeadLetters()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
	assert.Equal(t, "text", receive(t, texts))
	assert.Empty(t, deadLetters(t, q))

	cancel()
	waitClosed(t, numbers)
	waitClosed(t, texts)
}

func TestRetryDeadLetters(t *testing.T) {
	for name, direction := range directions {
		t.Run(name, func(t *testing.T) {
			q := newTestQueue[int](t, direction)
			for _, message := range []string{`"a"`, `"b"`, `"c"`} {
				require.NoError(t, q.produce(message))
			}
			for range 3 * MaxAttempts {
				require.Error(t, q.Consume(new(int)))
			}
			assert.Equal(t, []string{`"a"`, `"b"`, `"c"`}, deadLetters(t, q))

			count, err := q.RetryDeadLetters()
			require.NoError(t, err)
			assert.Equal(t, int64(3), count)
			assert.Empty(t, deadLetters(t, q))

			texts := New[string](q.name, direction)
			for _, want := range []string{"a", "b", "c"} {
				var got string
				require.NoError(t, texts.Consume(&got))
				assert.Equal(t, want, got)
			}
		})
	}
}

// Cancelling a subscription must not lose the task that nobody took, nor
// change the order.
func TestSubscribeCancelKeepsTasks(t *testing.T) {
	for name, direction := range directions {
		t.Run(name, func(t *testing.T) {
			q := newTestQueue[int](t, direction)
			for i := range 3 {
				require.NoError(t, q.Produce(&i))
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tasks, err := q.Subscribe(ctx)
			require.NoError(t, err)
			require.Eventually(t, func() bool { return q.Len() == 2 }, 3*time.Second, 5*time.Millisecond)
			cancel()
			// Reading earlier might still receive the task, which is fine too
			require.Eventually(t, func() bool { return q.Len() == 3 }, 3*time.Second, 5*time.Millisecond)
			waitClosed(t, tasks)

			for want := range 3 {
				var got int
				require.NoError(t, q.Consume(&got))
				assert.Equal(t, want, got)
			}
		})
	}
}

// A consumer that is busy with a task must not keep the others from working.
func TestSubscribeConsumersWorkInParallel(t *testing.T) {
	q := newTestQueue[int](t, LeftToRight)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Nobody reads from this one: it holds the first task
	busy, err := q.Subscribe(ctx)
	require.NoError(t, err)
	first := -1
	require.NoError(t, q.Produce(&first))
	require.Eventually(t, func() bool { return q.Len() == 0 }, 3*time.Second, 5*time.Millisecond)

	other, err := New[int](q.name, LeftToRight).Subscribe(ctx)
	require.NoError(t, err)
	for i := range 3 {
		require.NoError(t, q.Produce(&i))
		assert.Equal(t, i, receive(t, other))
	}

	assert.Equal(t, -1, receive(t, busy))
	cancel()
	waitClosed(t, busy)
	waitClosed(t, other)
}

// During a rollout the versions share a queue, so the messages have to stay
// plain JSON, both the new ones and those put back for another attempt.
func TestMessageFormat(t *testing.T) {
	q := newTestQueue[map[string]int](t, LeftToRight)

	// written by an older version
	require.NoError(t, redis.LPush(q.listName, `{"id":1}`))
	var data map[string]int
	require.NoError(t, q.Consume(&data))
	assert.Equal(t, map[string]int{"id": 1}, data)

	// written by this version
	require.NoError(t, q.Produce(&map[string]int{"id": 2}))
	list, err := redis.GetList(q.listName)
	require.NoError(t, err)
	assert.Equal(t, []string{`{"id":2}`}, list)

	// put back by this version, read by an older one
	wrongType := New[[]int](q.name, LeftToRight)
	require.Error(t, wrongType.Consume(new([]int)))
	message, err := redis.RPop(q.listName)
	require.NoError(t, err)
	assert.Equal(t, `{"id":2}`, strings.TrimSpace(message), "only white space is added")
	var old map[string]int
	require.NoError(t, json.Unmarshal([]byte(message), &old))
	assert.Equal(t, map[string]int{"id": 2}, old)

	// an older version puts a message back as it is, which keeps the count
	require.NoError(t, redis.LPush(q.listName, message))
	for range MaxAttempts - 1 {
		require.Error(t, wrongType.Consume(new([]int)))
	}
	assert.Equal(t, int64(0), q.Len())
	assert.Equal(t, []string{`{"id":2}`}, deadLetters(t, q))
}
