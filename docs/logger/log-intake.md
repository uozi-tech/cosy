# 日志直写

日志直写让 Cosy 不经阿里云 SLS，把 API 审计日志和运行日志直接发到支持直写协议的 log-store（`POST /intake/v1/logs`）。配置见 [日志直写配置](../settings/log-intake)。

## 接入

只要配好 `[log_intake]`，`logger.Init` 就会启动发送端，`logger.Sync` 负责冲刷与收尾，不需要额外代码。不走 `cosy.Boot`、只调 `logger.Init` 的进程同样可用：

```go
settings.Init("app.ini")
logger.Init(settings.ServerSettings.RunMode)
defer logger.Sync()
```

- 运行日志：配了 `DefaultLogStoreID` 时，每条日志用与 SLS 相同的 JSON 编码器编码、拆成字符串键值后发出，同一条日志在两条路上的字段逐字相同。批次的 `source.host` 是 `Source`（空则主机名），`topic` 为空，`tags` 为 `[["type","System"]]`。
- 审计日志：配了 `APILogStoreID` 时，`AuditMiddleware` 在[脱敏](./middleware#脱敏)、`logMapHandler` 与 MonitorReporter 之后把同一个 `logMap` 发出，`topic` 为 `audit`，`tags` 为 `[["type","audit"]]`。
- `LogPanicWithContext` 的 panic 记录也会进运行日志。
- 与 `[sls]` 互相独立：两边都配就两边都发（影子库对比用），只配一边就只发一边。
- 重复调用 `logger.Init` 时，上一次的发送端先在期限内发完再关闭。

## 发送端的行为

发送端在 `logintake` 包里，每个库一条流：

| 项目 | 行为 |
|------|------|
| 实例与序号 | 每次 `Init` 生成随机 `instance`；每个库的 `seq` 从 0 单调递增，重发时内容、序号、时间都不变 |
| 写入 | 只追加到内存队列，不阻塞调用方，不会 panic 到调用方 |
| 攒批 | 满 1000 行、约 2 MiB，或最早一行等了 1 秒就发；正文 gzip，单个批次压缩后超过 7 MiB 时先对半拆开 |
| 在途 | 每个库同时只有一个请求 |
| 200 | 完成 |
| 400 | 对半拆开重发，找出不合格的行，只丢弃这些行并计数；每个批次最多拆 40 次，之后仍被拒绝的部分整体丢弃。v1.37 及更早版本整批丢弃 |
| 413 | 对半拆开重发；单行仍超限就丢弃并计数 |
| 401 / 403 及其他 4xx、3xx | 保留，每分钟左右重试一次（配置修好后自己恢复），报错限频 |
| 503、其他 5xx、408、429、网络错误 | 指数退避（0.5 秒起，翻倍到 30 秒，带抖动）重试；有 `Retry-After` 时至少等它给的时间 |
| 内存上限 | 每个库 `MaxQueueBytes`（默认 32 MiB）。有 `SpoolDir` 时超出的最旧批次写盘；没有时丢最旧的并计数，恢复后补一行 `logintake_dropped` 说明丢了多少行 |
| 落盘 | 文件就是请求正文（gzip），原子写入（临时文件 + rename），目录 0700、文件 0600，文件名与内容都不含令牌。发送时先发盘上的；启动时接着发上一个实例留下的文件（带原来的 `instance` 与 `seq`，重发幂等）。读不出的文件改名为 `.bad` 隔离，最多留 8 个。总量超过 `MaxSpoolBytes` 时删最旧的并计数 |
| 退出 | `logger.Sync` 先等还没发出的审计记录（最多一半期限），再在 `FlushTimeoutSeconds` 内尽量发完；剩下的有 `SpoolDir` 就落盘，没有就丢弃并在标准错误里报数 |

自 v1.38.0 起：

- `URL` 是 `http://` 且不是本机地址时，启动时在标准错误中给出警告，因为令牌和日志会明文传输。发送不受影响，内网地址也会警告
- 发送过程中发生 panic 时，发送端丢弃当前批次（来自落盘文件的改名为 `.bad`）并重新开始，不再停止发送

发送端自己的诊断只写标准错误，每类 30 秒最多一条，从不经过 Cosy 的 logger，因此不会递归进自己。

## 计数

```go
for store, st := range logger.LogIntakeStats() {
    fmt.Printf("%s sent=%d retries=%d dropped=%d queued=%d spool=%d\n",
        store, st.SentLines, st.Retries, st.Dropped(), st.QueuedBytes, st.SpoolBytes)
}
```

`LogIntakeStats` 在 `Sync` 之后（下一次 `Init` 之前）仍返回最后的计数。

## 自定义去向

直写发送端是 `logger.Destination` 的一个实现，也可以注册自己的去向：

```go
unregister := logger.RegisterDestination(logger.KindRuntime, myDestination)
defer unregister()
```

`Send` 必须立即返回，并且不能经 Cosy 的 logger 写日志。注册了运行日志去向后，会话日志不再进请求内存缓冲（与有 SLS 时相同）。`Sync` 会关闭并移除所有去向。

## 关联日志

`QueryCorrelationLogs` 默认仍只读 SLS。只配了直写、没有 SLS 时，调试页查不到关联日志；可以用 `logger.SetCorrelationLogQuery` 换成自己的查询函数，调试页按 `logger.CanQueryCorrelationLogs()` 决定是否查询。

## 示例

`playground/logintake` 是一个不需要数据库与 Redis 的示例：

```bash
LOG_INTAKE_URL=http://127.0.0.1:9000 \
LOG_INTAKE_TOKEN=tli1.xxx \
LOG_INTAKE_SERVICE=demo \
LOG_INTAKE_API_LOG_STORE_ID=api-store \
LOG_INTAKE_DEFAULT_LOG_STORE_ID=default-store \
go run ./playground/logintake
```
