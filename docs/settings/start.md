# 设置

对于接口级简化的项目，由于没有自动引入设置，所以需要手动引用设置的初始化函数。

```go
package main

import (
	"flag"
	"github.com/uozi-tech/cosy/settings"
)

func main() {
	// 初始化设置
	var confPath string
	flag.StringVar(&confPath, "config", "app.ini", "Specify the configuration file")
	flag.Parse()

	settings.Init(confPath)

    // 其他代码
}
```

对于项目级简化，则不需要手动初始化。

## 配置方式

Cosy 支持多种配置方式：

1. **配置文件**：支持 INI、TOML、YAML 和 JSON 四种格式
2. **环境变量**：支持通过环境变量覆盖配置文件中的设置

配置的优先级为：**环境变量 > 配置文件**

## 环境变量配置

Cosy 支持通过环境变量来设置配置，环境变量名称格式为：`{PREFIX}{SECTION}_{FIELD}`

### 设置环境变量前缀

```go
package main

import (
	"flag"
	"github.com/uozi-tech/cosy/settings"
)

func main() {
	// 设置环境变量前缀
	settings.SetEnvPrefix("COSY_")

	// 初始化设置
	var confPath string
	flag.StringVar(&confPath, "config", "app.ini", "Specify the configuration file")
	flag.Parse()

	settings.Init(confPath)

	// 其他代码
}
```

### 环境变量示例

假设设置了前缀 `COSY_`，则环境变量名称为：

```bash
# App 配置 (字段名转换为 SCREAMING_SNAKE_CASE)
export COSY_APP_PAGE_SIZE=20
export COSY_APP_JWT_SECRET="39B4F75C-8E51-4E9C-87F5-94E40447B0E0"

# Server 配置
export COSY_SERVER_HOST="0.0.0.0"
export COSY_SERVER_PORT=8080
export COSY_SERVER_RUN_MODE="release"
export COSY_SERVER_ENABLE_HTTPS=true

# Database 配置
export COSY_DATABASE_HOST="localhost"
export COSY_DATABASE_PORT=5432
export COSY_DATABASE_USER="myuser"
export COSY_DATABASE_PASSWORD="mypassword"
export COSY_DATABASE_NAME="mydatabase"
export COSY_DATABASE_TABLE_PREFIX="t_"

# Redis 配置
export COSY_REDIS_ADDR="localhost:6379"
export COSY_REDIS_PASSWORD="myredispassword"
export COSY_REDIS_DB=0
```

如果没有设置前缀，则直接使用：

```bash
export APP_PAGE_SIZE=20
export SERVER_HOST="0.0.0.0"
export DATABASE_HOST="localhost"
```

## 配置文件格式

Cosy 支持四种配置文件格式：INI、TOML、YAML 和 JSON。默认情况下使用 INI 格式，但您可以通过构建标签选择使用 TOML、YAML 或 JSON 格式。

::: tip
示例中的 `RunMode = debug` 用于开发环境。自 v1.38.0 起，不写 `RunMode` 时使用 `release`，生产环境请使用 `release`，区别见[运行模式](#运行模式)。
:::

### 使用 INI 格式 (默认)

默认情况下，将 `app.ini` 放在与二进制文件相同的目录中即可。

```ini
[app]
PageSize  = 20
JwtSecret = 39B4F75C-8E51-4E9C-87F5-94E40447B0E0

[server]
Host        = 127.0.0.1
Port        = 9000
RunMode     = debug
BaseUrl     = https://api.example.com
EnableHTTPS = false
SSLCert     = /path/to/certificate.pem
SSLKey      = /path/to/key.pem

[database]
User = postgres
Password =
Host = 127.0.0.1
Port = 5432
Name = my-database
TablePrefix = t_

[redis]
Addr = 127.0.0.1:6379
Password =
DB = 0
Prefix = my-prefix
```

**注意**：配置文件中的任何设置都可以通过对应的环境变量进行覆盖。例如，上述 `server.Port` 可以通过环境变量 `COSY_SERVER_PORT` 覆盖。字段名会自动转换为 SCREAMING_SNAKE_CASE 格式。

### 使用 TOML 格式

如果要使用 TOML 格式，需要在构建时添加 `toml_settings` 标签：

```bash
go build -tags toml_settings
```

然后将 `app.toml` 放在与二进制文件相同的目录中：

```toml
[app]
PageSize = 20
JwtSecret = "39B4F75C-8E51-4E9C-87F5-94E40447B0E0"

[server]
Host = "127.0.0.1"
Port = 9000
RunMode = "debug"
BaseUrl = "https://api.example.com"
EnableHTTPS = false
SSLCert = "/path/to/certificate.pem"
SSLKey = "/path/to/key.pem"

[database]
User = "postgres"
Password = ""
Host = "127.0.0.1"
Port = 5432
Name = "my-database"
TablePrefix = "t_"

[redis]
Addr = "127.0.0.1:6379"
Password = ""
DB = 0
Prefix = "my-prefix"
```

**注意**：与 INI 格式一样，TOML 配置文件中的任何设置都可以通过对应的环境变量进行覆盖。

### 使用 YAML 格式

如果要使用 YAML 格式，需要在构建时添加 `yaml_settings` 标签：

```bash
go build -tags yaml_settings
```

然后将 `app.yaml` 放在与二进制文件相同的目录中：

```yaml
app:
  pagesize: 20
  jwtsecret: "39B4F75C-8E51-4E9C-87F5-94E40447B0E0"

server:
  host: "127.0.0.1"
  port: 9000
  runmode: "debug"
  baseurl: "https://api.example.com"
  enablehttps: false
  sslcert: "/path/to/certificate.pem"
  sslkey: "/path/to/key.pem"

database:
  user: "postgres"
  password: ""
  host: "127.0.0.1"
  port: 5432
  name: "my-database"
  tableprefix: "t_"

redis:
  addr: "127.0.0.1:6379"
  password: ""
  db: 0
  prefix: "my-prefix"
```

**注意**：YAML 格式的键名为 Go 结构体字段名的全小写形式（例如 `PageSize` 对应 `pagesize`，`JwtSecret` 对应 `jwtsecret`）。与其他格式一样，YAML 配置文件中的任何设置都可以通过对应的环境变量进行覆盖。

### 使用 JSON 格式

如果要使用 JSON 格式，需要在构建时添加 `json_settings` 标签：

```bash
go build -tags json_settings
```

然后将 `app.json` 放在与二进制文件相同的目录中：

```json
{
  "app": {
    "PageSize": 20,
    "JwtSecret": "39B4F75C-8E51-4E9C-87F5-94E40447B0E0"
  },
  "server": {
    "Host": "127.0.0.1",
    "Port": 9000,
    "RunMode": "debug",
    "BaseUrl": "https://api.example.com",
    "EnableHTTPS": false,
    "SSLCert": "/path/to/certificate.pem",
    "SSLKey": "/path/to/key.pem"
  },
  "database": {
    "User": "postgres",
    "Password": "",
    "Host": "127.0.0.1",
    "Port": 5432,
    "Name": "my-database",
    "TablePrefix": "t_"
  },
  "redis": {
    "Addr": "127.0.0.1:6379",
    "Password": "",
    "DB": 0,
    "Prefix": "my-prefix"
  }
}
```

**注意**：JSON 格式支持使用 Go 结构体字段名（例如 `PageSize`）或结构体 `json` 标签名称（例如 `page_size`）作为键名。与其他格式一样，JSON 配置文件中的任何设置都可以通过对应的环境变量进行覆盖。

::: warning 构建标签互斥
`toml_settings`、`yaml_settings` 和 `json_settings` 三个构建标签互斥。一次构建只能选择其中一种非默认配置格式；不传入这些标签时使用默认 INI 格式。
:::

## 配置组合使用

### 最佳实践

推荐的配置方式是将基础配置放在配置文件中，将敏感信息和环境特定的配置通过环境变量提供：

**配置文件 (app.ini)**：
```ini
[app]
PageSize = 20

[server]
Host = 127.0.0.1
Port = 9000
RunMode = debug

[database]
Host = 127.0.0.1
Port = 5432
Name = my-database
TablePrefix = t_
```

**环境变量**：
```bash
# 生产环境中的敏感信息
export COSY_APP_JWT_SECRET="production-secret-key"
export COSY_DATABASE_USER="prod_user"
export COSY_DATABASE_PASSWORD="secure_password"

# 环境特定的配置
export COSY_SERVER_RUN_MODE="release"
export COSY_REDIS_ADDR="redis.production.com:6379"
export COSY_REDIS_PASSWORD="redis_password"
```

这样可以确保：
- 基础配置在代码库中可见和可维护
- 敏感信息不会泄露到代码库中
- 不同环境可以使用不同的配置值

## 运行模式

`RunMode` 可以是 `release`、`debug` 或 `test`，其他值会让应用在启动时退出。

自 v1.38.0 起，没有设置 `RunMode`（或设置为空）时使用 `release`，此前使用 `debug`。在配置文件或环境变量里显式设置的值不受影响。各模式的区别：

| | `release` | `debug`、`test` |
|---|---|---|
| 非 Cosy 错误（如数据库错误）返回给客户端的内容 | 固定为 `Server Error` | 错误原文 |
| panic 时返回给客户端的内容 | 固定为 `Server Error` | panic 的内容 |
| 日志级别 | `Info` 及以上 | 全部 |
| SQL 日志 | 只有慢查询和出错的语句 | 全部语句 |

开发环境如果依赖这些细节，请在配置文件里写明 `RunMode = debug`，或者设置环境变量 `SERVER_RUN_MODE=debug`。

## 协议支持

Cosy 支持多种 HTTP 协议，包括 HTTP/1.1、HTTP/2 和 HTTP/3：

- `EnableHTTPS`：是否启用 HTTPS，设置为 `true` 开启
- `SSLCert`：SSL 证书文件路径
- `SSLKey`：SSL 密钥文件路径
- `EnableH2`：是否启用 HTTP/2 支持
- `EnableH3`：是否启用 HTTP/3 支持

当 `EnableHTTPS` 设置为 `true` 时，服务器将使用 HTTPS 协议启动，否则使用 HTTP。

## 反向代理与客户端 IP

- `TrustedProxies`：信任的反向代理，填 IP 地址或 CIDR 网段，可以有多个。只有请求来自其中的地址时，`c.ClientIP()` 才会采用 `X-Forwarded-For` 和 `X-Real-IP` 请求头里的地址。默认为空，即不信任任何代理。

::: code-group

```ini [INI]
[server]
TrustedProxies = 127.0.0.1, 10.0.0.0/8
```

```toml [TOML]
[server]
TrustedProxies = ["127.0.0.1", "10.0.0.0/8"]
```

```yaml [YAML]
server:
  trustedproxies:
    - "127.0.0.1"
    - "10.0.0.0/8"
```

```json [JSON]
{
  "server": {
    "TrustedProxies": ["127.0.0.1", "10.0.0.0/8"]
  }
}
```

```bash [环境变量]
export SERVER_TRUSTED_PROXIES="127.0.0.1,10.0.0.0/8"
```

:::

::: warning 升级到 v1.38.0 时需要处理
自 v1.38.0 起默认不信任任何代理，此前会信任所有来源，任何客户端都能用 `X-Forwarded-For` 伪造自己的 IP。

部署在 Nginx、Ingress 或负载均衡之后的项目必须设置 `TrustedProxies`，否则 `c.ClientIP()`、审计日志里的 `ip`，以及基于 IP 的限流和白名单得到的都是代理的地址。收到来自未信任地址的转发请求头时，日志里会出现一条包含 `TrustedProxies` 的警告，每次启动只记录一次。

INI 格式中，`TrustedProxies =` 留空不会清除代码里设置的默认值；需要清除时请在代码中设置。

不要为了省事填写 `0.0.0.0/0`，那等于恢复到可以伪造的状态。`TrustedProxies` 里有无法解析的地址时，应用会在启动时退出。通过 unix socket 收到的请求总是受信任。
:::

## 超时

| 配置项 | 默认值 | 说明 |
|---|---|---|
| `ReadHeaderTimeoutSeconds` | 10 秒 | 客户端发完请求头的时限 |
| `IdleTimeoutSeconds` | 120 秒 | keep-alive 连接等待下一个请求的时间 |
| `ReadTimeoutSeconds` | 不限 | 客户端发完整个请求（含请求体）的时限 |
| `WriteTimeoutSeconds` | 不限 | 处理请求并写完响应的时限 |
| `ShutdownTimeoutSeconds` | 15 秒 | 优雅关闭时等待进行中请求的时间 |

单位均为秒，`0` 表示使用默认值。`ReadHeaderTimeoutSeconds` 和 `IdleTimeoutSeconds` 设置为负数表示不限时。

自 v1.38.0 起，前两项默认生效，此前没有任何超时，慢速连接可以一直占用资源。它们不影响已经建立的 WebSocket，也不影响耗时较长的响应。

::: tip
- `WriteTimeoutSeconds` 会中断 SSE、大文件下载等长时间的响应，所以默认不启用。
- 负载均衡与后端之间保持空闲连接的时间应当短于 `IdleTimeoutSeconds`，否则它可能把请求发到刚被关闭的连接上。如果负载均衡的空闲时间超过 120 秒，请相应调大此项。
:::

## 分页大小限制

- `[app]` 的 `MaxPageSize`：客户端通过 `page_size` 参数可以请求的最大分页大小。默认 `0` 表示使用内置上限 1000，设置为负数关闭限制。超过上限的请求按上限返回。`page_size=-1` 表示请求全部数据，有上限时同样按上限返回。

自 v1.38.0 起默认生效，此前没有上限。依赖 `page_size=-1` 一次取回全部数据的项目需要调整此项，或者改为分页读取。

## 数据库连接加密

自 v1.38.0 起，`[database]` 的 `SSLMode` 决定数据库连接是否加密，对应的环境变量是 `DATABASE_SSL_MODE`。它由数据库驱动读取，需要同时升级到支持该配置的驱动版本，旧版本的驱动会忽略它。

| 数据库 | 可选值 |
|---|---|
| Postgres | `disable`（默认）、`require`、`verify-ca`、`verify-full`、`prefer` |
| MySQL | `false`（默认）、`true`、`skip-verify`、`preferred` |

留空时使用驱动的默认值，即不加密，与此前一致。

::: tip
只有 Postgres 的 `verify-full` 和 MySQL 的 `true` 会同时校验证书及其主机名，可以防止中间人攻击。`prefer`、`preferred` 在服务端不支持加密时会改用明文连接。
:::

## Redis 连接

自 v1.38.0 起，`[redis]` 支持 ACL 用户、TLS 和超时：

| 配置项 | 默认值 | 说明 |
|---|---|---|
| `Username` | 空 | ACL 用户名，需要与 `Password` 一起使用。空表示 `default` 用户 |
| `EnableTLS` | `false` | 使用 TLS 连接并校验服务端证书 |
| `TLSRootCert` | 空 | 校验服务端证书的 CA 证书文件（PEM）。空表示使用系统证书 |
| `TLSServerName` | 空 | 证书上的主机名。空表示 `Addr` 中的主机 |
| `DialTimeoutSeconds` | 5 秒 | 建立连接的时限 |
| `ReadTimeoutSeconds` | 5 秒 | 等待响应的时限 |
| `WriteTimeoutSeconds` | 同 `ReadTimeoutSeconds` | 发送命令的时限 |

三个超时的单位均为秒，`0` 或负数表示使用默认值。

```ini
[redis]
Addr        = redis.example.com:6380
Username    = my-app
Password    = my-password
EnableTLS   = true
TLSRootCert = /etc/redis/ca.pem
```

## 请求体大小限制

- `PayloadMaxBytes`：请求体大小上限（单位：字节），由 router 中间件对所有路由生效，CRUD 管线与 `BindAndValid` 内部再兜底一次。默认 `0` 表示使用内置上限 10 MiB；设置为负数关闭限制。超限请求会在解析前被拒绝：CRUD 管线返回 406，`BindAndValid` 返回 413。

## 入参字符串修剪

- `DisablePayloadTrim`：设置为 `true` 时关闭入参字符串的默认修剪。默认 `false`，即 CRUD 管线与 `BindAndValid` 会去掉每个字符串首尾的空白与不可见字符，详见[验证器 · 默认修剪](../validator/validator.md#默认修剪首尾空白与不可见字符)。只想放过个别字段时，优先用 `notrim` 规则，不要整体关闭。

详细的配置说明，请参考：
- [环境变量配置](environment-variables.md) - 环境变量的详细配置和使用方法
- [协议支持配置](protocol.md) - 多协议支持和 HTTPS 的详细配置

## 指定配置文件

如果需要指定不同的配置文件路径，可以使用 `-config` 参数。

假设有一个二进制文件 main：

```bash
# 使用 INI 格式
./main -config app.testing.ini

# 使用 TOML 格式 (如果使用 toml_settings 构建标签)
./main -config app.testing.toml

# 使用 YAML 格式 (如果使用 yaml_settings 构建标签)
./main -config app.testing.yaml

# 使用 JSON 格式 (如果使用 json_settings 构建标签)
./main -config app.testing.json

# 结合环境变量使用
COSY_DATABASE_HOST="test.db.com" ./main -config app.testing.ini
```

**注意**：无论使用哪种配置文件，环境变量都可以覆盖配置文件中的设置。这使得在不同环境中部署时非常灵活。
