# 日志直写配置

`[log_intake]` 让 Cosy 不经阿里云 SLS，把 API 审计日志和运行日志直接发到支持直写协议的 log-store（`POST /intake/v1/logs`）。它与 [`[sls]`](./sls) 互相独立：两边都配就两边都发，只配一边就只发一边。发送端的行为见 [日志直写](../logger/log-intake)。

## 配置项

```ini
[log_intake]
URL = https://log-store.example.com
Token = tli1.xxxxx
APILogStoreID = api-store-id
DefaultLogStoreID = default-store-id
Service = my-api
Version = 1.2.3
Source =
SpoolDir = /var/lib/my-api/log-intake
MaxQueueBytes = 0
MaxSpoolBytes = 0
FlushTimeoutSeconds = 0
```

| 配置项 | 类型 | 必填 | 说明 |
|--------|------|------|------|
| `URL` | string | ✅ | log-store 的地址，不含路径 |
| `Token` | string | ✅ | api-go 签发的令牌，只放进 `Authorization: Bearer` 请求头 |
| `APILogStoreID` | string | 二选一 | 审计日志写入的库 ID；空则不发审计 |
| `DefaultLogStoreID` | string | 二选一 | 运行日志写入的库 ID；空则不发运行日志 |
| `Service` | string | ✅ | 服务名，写成行的 `__tag__:service` |
| `Version` | string | ❌ | 版本号，写成行的 `__tag__:version` |
| `Source` | string | ❌ | 行的 `__source__`，空则取主机名（与 `[sls] Source` 同义） |
| `SpoolDir` | string | ❌ | 发不出去的批次落盘的目录；空则不落盘，超限时丢弃 |
| `MaxQueueBytes` | int64 | ❌ | 每个库在内存里最多攒多少字节，0 表示 32 MiB |
| `MaxSpoolBytes` | int64 | ❌ | 每个库落盘最多占多少字节，超出删最旧的文件，0 表示 512 MiB |
| `FlushTimeoutSeconds` | int | ❌ | `logger.Sync` 时最多再发多久，之后落盘或丢弃，0 表示 5 秒 |

`URL`、`Token`、`Service` 齐了且两个库 ID 至少有一个时 `settings.LogIntakeSettings.Enable()` 为真。

环境变量的前缀是 `LOG_INTAKE_`，例如 `LOG_INTAKE_API_LOG_STORE_ID`，完整列表见 [环境变量配置](./environment-variables)。

## 注意

- 令牌只出现在请求头里，不会写进日志、错误信息或落盘文件。
- `SpoolDir` 由进程自己创建，权限 0700，文件 0600。每个进程用自己的目录；共用目录不会写坏数据，但同一批可能被两个进程各发一次（接收端按「实例 + 序号」去重）。
- `FlushTimeoutSeconds` 与 `[server] ShutdownTimeoutSeconds` 先后执行，两者之和要小于容器的终止宽限期。
