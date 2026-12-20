# 函数参考

## Get
获取指定键的值。
```go
func Get(key string) (string, error)
```
## Incr
将指定键的值增加 1。
```go
func Incr(key string) (int64, error)
```

## Decr
将指定键的值减少 1。
```go
func Decr(key string) (int64, error)
```

## Set
设置指定键的值和过期时间。
```go
func Set(key string, value any, exp time.Duration) error
```

## Del
删除一个或多个键。
```go
func Del(key ...string) error
```

自 `v1.38.0` 起，`redis.Del(keys...)` 不再改写传入的切片；此前切片里的键名会被加上前缀，再次使用这个切片会找不到键。

## SetEx
原子操作设置指定键的值，存在则覆盖，并设置过期时间。
```go
func SetEx(key string, value any, exp time.Duration) error
```

## SetNx
原子操作设置指定键的值，存在则不覆盖，并设置过期时间。返回值表示是否设置成功，键已存在时为 `false`。
```go
func SetNx(key string, value any, exp time.Duration) (bool, error)
```

```go
ok, err := redis.SetNx("import:"+id, 1, time.Minute)
if err != nil {
    return err
}
if !ok {
    return errors.New("正在导入")
}
```

::: warning 不兼容变更
自 `v1.38.0` 起 `SetNx` 返回 `(bool, error)`，此前只返回 `error`，而且键已存在时也是 `nil`，无法判断是否设置成功。升级时请检查所有调用：用它做去重或互斥的代码必须判断返回的 `bool`；不关心结果的写成 `_, err := redis.SetNx(...)`。
:::

## TTL
获取指定键的剩余有效时间。键没有设置过期时间时返回 `-1`，键不存在时返回 `-2`（单位为纳秒，即 `time.Duration(-1)` 和 `time.Duration(-2)`）。
```go
// 查询失败时记录错误日志并返回 0
func TTL(key string) time.Duration

// 自 v1.38.0 起提供，查询失败时返回错误
func TTLWithError(key string) (time.Duration, error)
```

Redis 不可用时 `TTL` 返回 `0`，与“已过期”难以区分。封禁、限流等依赖有效时间做判断的场景请使用 `TTLWithError` 并处理错误。

## Expire
设置指定键的过期时间。
```go
func Expire(key string, exp time.Duration) error
```

## Keys
获取模式匹配的键名列表，返回的键名不含前缀，顺序不固定。
```go
func Keys(pattern string) ([]string, error)
```

自 `v1.38.0` 起使用 `SCAN` 分批遍历，不再使用会阻塞整个 Redis 的 `KEYS`。遍历不是某一时刻的快照，期间新增或删除的键可能不在结果中；它仍要遍历整个库，不适合在请求中频繁调用。

通配符只在 `pattern` 中有效。自 `v1.38.0` 起，配置项 Prefix 中的 `*`、`?`、`[`、`]`、`\` 按普通字符处理；此前它们会被当作通配符，可能匹配到其他应用的键或导致 panic。

## Exists
判断指定键是否存在。
```go
func Exists(key string) (bool, error)
```

## Do
执行指定命令。
```go
func Do(command string, args ...any) (any, error)
```

## Eval
执行 `Lua` 脚本。
```go
func Eval(script string, numKeys int64, keys []string, args []any) (any, error)
```
