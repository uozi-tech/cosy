# 连接到 Redis

对于使用 Cosy 接口级简化的项目，由于没有使用 Cosy 的内核，所以需要启动 Redis 服务，并在配置文件中设置连接信息。
```go
import (
    "github.com/uozi-tech/cosy/redis"
)

func main() {
	// ...
	redis.Init()
	// ...
}
```

如果使用了项目级简化的方案，则只需要在配置文件中配置 Redis 的连接信息即可。
```ini
[redis]
Addr     = 127.0.0.1:6379
Password =
DB       = 0
Prefix   = my-prefix
```

## 连接选项

自 `v1.38.0` 起，可以配置用户名、TLS 和超时。以下配置项都可以省略，省略时行为与之前相同。

| 配置项 | 环境变量 | 说明 | 默认值 |
| --- | --- | --- | --- |
| Username | `REDIS_USERNAME` | ACL 用户名，需要与 Password 一起使用 | 空，即 `default` 用户 |
| EnableTLS | `REDIS_ENABLE_TLS` | 使用 TLS 连接并校验服务端证书 | `false` |
| TLSRootCert | `REDIS_TLS_ROOT_CERT` | 校验服务端证书的 CA 证书文件（PEM） | 空，即使用系统证书 |
| TLSServerName | `REDIS_TLS_SERVER_NAME` | 证书上的主机名，与 Addr 中的主机不同时（例如经过隧道或使用 IP 连接）需要设置 | 空，即 Addr 中的主机 |
| DialTimeoutSeconds | `REDIS_DIAL_TIMEOUT_SECONDS` | 建立连接的超时秒数 | `0`，即 5 秒 |
| ReadTimeoutSeconds | `REDIS_READ_TIMEOUT_SECONDS` | 等待响应的超时秒数 | `0`，即 5 秒 |
| WriteTimeoutSeconds | `REDIS_WRITE_TIMEOUT_SECONDS` | 发送命令的超时秒数 | `0`，即与 ReadTimeoutSeconds 相同 |

```ini
[redis]
Addr        = redis.example.com:6380
Username    = my-app
Password    = my-password
Prefix      = my-prefix
EnableTLS   = true
TLSRootCert = /etc/redis/ca.pem
```

证书始终会被校验。使用自签名证书时，请把签发它的 CA 证书（或证书本身）配置到 TLSRootCert。

::: tip
设置了环境变量前缀时，环境变量名也要带上前缀，例如 `COSY_REDIS_USERNAME`。

自 `v1.38.0` 起，把 `settings.RedisSettings` 编码为 JSON 时不再包含 Password，用 `json.Unmarshal` 也不会再写入它；使用 `json_settings` 构建标签时，配置文件中的 Password 不受影响，仍会正常读取和保存。
:::
