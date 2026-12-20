# 简单队列

从 `v1.14.0` 版本开始，我们引入队列用于主服务和微服务之间的通信。

::: tip 注意
需要使用 Redis

当前简单队列的底层实现逻辑基于 Redis List，在应用层做有一定的重试机制，但是没有类似 Stream 中的 ACK 机制。
:::

::: tip 线程安全
从 `v1.15.1` 版本开始，Subscribe 方法内部使用分布式锁确保消息消费的线程安全，一条消息只会被一个订阅者取到。
:::

## 初始化

```go
// New create a new queue
func New[T any](name string, direction Direction) *Queue[T]
```

### 方向

从左到右
```go
NewQueue[T](name string, queue.LeftToRight) *Queue[T]
```

从右到左
```go
NewQueue[T](name string, queue.RightToLeft) *Queue[T]
```

## 生产者
```go
// Produce send data to the queue
func (q *Queue[T]) Produce(data *T) error
```

## 消费者

### 轮询方式
```go
// Consume receive data from the queue with retry mechanism
func (q *Queue[T]) Consume(data *T) error
```

消息无法解析为 `T` 时返回错误，消息会放回队尾等待重试，参见[无法解析的消息](#无法解析的消息)。队列为空时返回 go-redis 的 `redis.Nil`。

### 订阅方式（推荐）

从 `v1.15.0` 版本开始，我们引入了基于 Redis Pub/Sub 的订阅机制，相比轮询方式，具有以下优势：
- 实时通知：任务产生后立即通知，无需轮询等待
- 资源节约：没有任务时不消耗处理资源
- 支持多消费者：多个消费者可以同时订阅同一队列
- 线程安全：使用分布式锁确保消息不会被重复消费

```go
// Subscribe creates a subscription to receive new task notifications
// Returns a channel that will receive task data whenever new tasks are added
func (q *Queue[T]) Subscribe(ctx context.Context) (<-chan T, error)
```

使用示例：
```go
// 创建上下文（可设置超时或取消）
ctx, cancel := context.WithCancel(context.Background())
defer cancel()

// 创建队列并订阅
queue := queue.New[TaskType]("my_task_queue", queue.LeftToRight)
taskChannel, err := queue.Subscribe(ctx)
if err != nil {
    log.Fatal(err)
}

// 处理接收到的任务
for task := range taskChannel {
    // 处理任务...
    processTask(task)
}
```

::: tip 订阅机制说明
1. 订阅开始时以及每次收到新任务通知时，依次取出队列中的消息，直到队列为空
2. 每次取消息前先获取分布式锁，取出后立即释放，因此持有 `Lock()` 可以暂停所有订阅者取消息
3. 消息解析成功后发送到 channel，等待您的代码接收
4. Redis 出错或锁被长时间占用时，稍后自动重试
:::

自 `v1.38.0` 起，订阅的行为有以下变化：

- **取消订阅不再丢失消息**：`ctx` 取消时，已经取出但还没有被接收的消息会放回队列原来的位置，然后才关闭 channel。请用 `for task := range taskChannel` 读取到 channel 关闭之后再退出进程，这样消息才来得及放回。
- **多个订阅者真正并行**：等待您的代码接收消息时不再持有分布式锁，一个订阅者处理得慢不会挡住其他订阅者。多个订阅者之间不保证处理顺序；需要严格按顺序处理时，只使用一个订阅者。
- **无法解析的消息不再无限重试**，见下一节。

::: warning
队列没有 ACK 机制：消息被您的代码接收之后，如果处理失败或进程崩溃，消息不会自动恢复。
:::

### 无法解析的消息

一条消息无法解析为 `T`（例如格式错误，或生产者与消费者的版本不一致）时，会放回队尾，让其他消费者有机会处理它。`v1.38.0` 之前这样的消息会被无限次重试，占满 CPU 和 Redis 连接；自 `v1.38.0` 起：

- 一条消息最多尝试 `queue.MaxAttempts`（5）次，之后移入死信列表并记录一条错误日志，不会被丢弃。
- 使用订阅方式时，两次尝试之间会等待 1、2、4、8 秒，期间其他消息照常处理。等待时间记录在消息中，对所有订阅者有效，因此同时运行多个旧版本消费者也不会很快用完尝试次数；还没有尝试过这条消息的订阅者可以提前尝试一次，解析失败时不计入次数。
- 使用轮询方式时没有等待时间，每次 `Consume` 都会计入次数。

```go
// 查看死信，返回原始 JSON，最早的在前
func (q *Queue[T]) DeadLetters() ([]string, error)

// 把死信放回队列重新尝试，返回放回的数量。例如在消费者升级之后调用
func (q *Queue[T]) RetryDeadLetters() (int64, error)
```

死信保存在 Redis 列表 `<前缀>:<队列名>__left__dead`（方向为从右到左时是 `__right__dead`）中，没有数量上限也不会过期，请留意错误日志并及时处理。

::: tip 滚动升级
消息格式没有变化，`v1.38.0` 与更早的版本可以同时读写同一个队列。尝试次数和下次尝试的时间用 JSON 之后的空白字符（空格、制表符、换行符）记录，任何 JSON 解析器都会忽略它们；直接从 Redis 读取消息并按字符串比较的程序需要先去掉末尾的空白字符。
:::

## 获取长度
```go
// Len retrieve the queue len
func (q *Queue[T]) Len() (result int64)
```

## 获取锁
```go
// Lock acquire a lock for the queue
func (q *Queue[T]) Lock() error
```

## 释放锁
```go
// Unlock releases the lock associated with the queue.
// If no lock is held, it returns nil.
func (q *Queue[T]) Unlock() error
```

## 清空队列
```go
// Clean completely empties the queue
func (q *Queue[T]) Clean() error
```

此方法主要用于测试场景或需要重置队列的情况。自 `v1.38.0` 起，死信也会一并清空。
