# 环境变量配置

Cosy 支持通过环境变量来配置应用程序，这对于容器化部署和不同环境的配置管理非常有用。

## 环境变量命名规则

环境变量名称格式为：`{PREFIX}{SECTION}_{FIELD}`

- `PREFIX`：可选的前缀，通过 `settings.SetEnvPrefix()` 设置
- `SECTION`：配置段名，对应配置文件中的段名（如 app、server、database）
- `FIELD`：字段名，会自动从 Go 字段名转换为 SCREAMING_SNAKE_CASE 格式

**字段名转换规则**：
- `PageSize` → `PAGE_SIZE`
- `JwtSecret` → `JWT_SECRET`
- `RunMode` → `RUN_MODE`
- `EnableHTTPS` → `ENABLE_HTTPS`

所有名称都使用**大写字母**和**下划线**分隔。

## 设置环境变量前缀

```go
package main

import (
    "github.com/uozi-tech/cosy/settings"
)

func main() {
    // 设置前缀（可选）
    settings.SetEnvPrefix("COSY_")

    // 初始化设置
    settings.Init("app.ini")

    // 其他代码...
}
```

## 环境变量映射

### App 配置段

| 配置项 | 环境变量 (无前缀) | 环境变量 (前缀: COSY_) | 类型 | 说明 |
|--------|------------------|----------------------|------|------|
| PageSize | `APP_PAGE_SIZE` | `COSY_APP_PAGE_SIZE` | int | 分页大小 |
| MaxPageSize | `APP_MAX_PAGE_SIZE` | `COSY_APP_MAX_PAGE_SIZE` | int | 客户端可请求的最大分页大小，默认 1000，负数表示不限制 |
| JwtSecret | `APP_JWT_SECRET` | `COSY_APP_JWT_SECRET` | string | JWT 密钥 |

### Server 配置段

| 配置项 | 环境变量 (无前缀) | 环境变量 (前缀: COSY_) | 类型 | 说明 |
|--------|------------------|----------------------|------|------|
| Host | `SERVER_HOST` | `COSY_SERVER_HOST` | string | 服务器主机地址 |
| Port | `SERVER_PORT` | `COSY_SERVER_PORT` | int | 服务器端口 |
| RunMode | `SERVER_RUN_MODE` | `COSY_SERVER_RUN_MODE` | string | 运行模式，可选 `release`、`debug`、`test`，默认 `release` |
| BaseUrl | `SERVER_BASE_URL` | `COSY_SERVER_BASE_URL` | string | 基础 URL |
| EnableHTTPS | `SERVER_ENABLE_HTTPS` | `COSY_SERVER_ENABLE_HTTPS` | bool | 启用 HTTPS |
| SSLCert | `SERVER_SSL_CERT` | `COSY_SERVER_SSL_CERT` | string | SSL 证书路径 |
| SSLKey | `SERVER_SSL_KEY` | `COSY_SERVER_SSL_KEY` | string | SSL 密钥路径 |
| EnableH2 | `SERVER_ENABLE_H2` | `COSY_SERVER_ENABLE_H2` | bool | 启用 HTTP/2，默认 `false` |
| EnableH3 | `SERVER_ENABLE_H3` | `COSY_SERVER_ENABLE_H3` | bool | 启用 HTTP/3，默认 `false` |
| TrustedProxies | `SERVER_TRUSTED_PROXIES` | `COSY_SERVER_TRUSTED_PROXIES` | []string | 信任的反向代理，多个地址用逗号分隔，默认不信任任何代理 |
| ReadHeaderTimeoutSeconds | `SERVER_READ_HEADER_TIMEOUT_SECONDS` | `COSY_SERVER_READ_HEADER_TIMEOUT_SECONDS` | int | 读取请求头的时限，默认 10 秒 |
| IdleTimeoutSeconds | `SERVER_IDLE_TIMEOUT_SECONDS` | `COSY_SERVER_IDLE_TIMEOUT_SECONDS` | int | 空闲连接的保留时间，默认 120 秒 |
| ReadTimeoutSeconds | `SERVER_READ_TIMEOUT_SECONDS` | `COSY_SERVER_READ_TIMEOUT_SECONDS` | int | 读取整个请求的时限，默认不限 |
| WriteTimeoutSeconds | `SERVER_WRITE_TIMEOUT_SECONDS` | `COSY_SERVER_WRITE_TIMEOUT_SECONDS` | int | 处理并写完响应的时限，默认不限 |
| ShutdownTimeoutSeconds | `SERVER_SHUTDOWN_TIMEOUT_SECONDS` | `COSY_SERVER_SHUTDOWN_TIMEOUT_SECONDS` | int | 优雅关闭的等待时间，默认 15 秒 |

### Database 配置段

| 配置项 | 环境变量 (无前缀) | 环境变量 (前缀: COSY_) | 类型 | 说明 |
|--------|------------------|----------------------|------|------|
| User | `DATABASE_USER` | `COSY_DATABASE_USER` | string | 数据库用户名 |
| Password | `DATABASE_PASSWORD` | `COSY_DATABASE_PASSWORD` | string | 数据库密码 |
| Host | `DATABASE_HOST` | `COSY_DATABASE_HOST` | string | 数据库主机 |
| Port | `DATABASE_PORT` | `COSY_DATABASE_PORT` | int | 数据库端口 |
| Name | `DATABASE_NAME` | `COSY_DATABASE_NAME` | string | 数据库名称 |
| TablePrefix | `DATABASE_TABLE_PREFIX` | `COSY_DATABASE_TABLE_PREFIX` | string | 表前缀 |
| SSLMode | `DATABASE_SSL_MODE` | `COSY_DATABASE_SSL_MODE` | string | 数据库连接的加密方式，取值见[数据库连接加密](./start#数据库连接加密) |

### Redis 配置段

| 配置项 | 环境变量 (无前缀) | 环境变量 (前缀: COSY_) | 类型 | 说明 |
|--------|------------------|----------------------|------|------|
| Addr | `REDIS_ADDR` | `COSY_REDIS_ADDR` | string | Redis 地址 |
| Username | `REDIS_USERNAME` | `COSY_REDIS_USERNAME` | string | ACL 用户名，需要与 Password 一起使用，默认为空 |
| Password | `REDIS_PASSWORD` | `COSY_REDIS_PASSWORD` | string | Redis 密码 |
| DB | `REDIS_DB` | `COSY_REDIS_DB` | int | Redis 数据库编号 |
| Prefix | `REDIS_PREFIX` | `COSY_REDIS_PREFIX` | string | Redis 键前缀 |
| EnableTLS | `REDIS_ENABLE_TLS` | `COSY_REDIS_ENABLE_TLS` | bool | 使用 TLS 连接并校验服务端证书，默认 `false` |
| TLSRootCert | `REDIS_TLS_ROOT_CERT` | `COSY_REDIS_TLS_ROOT_CERT` | string | 校验服务端证书的 CA 证书文件，默认使用系统证书 |
| TLSServerName | `REDIS_TLS_SERVER_NAME` | `COSY_REDIS_TLS_SERVER_NAME` | string | 证书上的主机名，默认为 Addr 中的主机 |
| DialTimeoutSeconds | `REDIS_DIAL_TIMEOUT_SECONDS` | `COSY_REDIS_DIAL_TIMEOUT_SECONDS` | int | 建立连接的时限，默认 5 秒 |
| ReadTimeoutSeconds | `REDIS_READ_TIMEOUT_SECONDS` | `COSY_REDIS_READ_TIMEOUT_SECONDS` | int | 等待响应的时限，默认 5 秒 |
| WriteTimeoutSeconds | `REDIS_WRITE_TIMEOUT_SECONDS` | `COSY_REDIS_WRITE_TIMEOUT_SECONDS` | int | 发送命令的时限，默认与 ReadTimeoutSeconds 相同 |

### Log 与 SLS 配置段

| 配置项 | 环境变量 (无前缀) | 环境变量 (前缀: COSY_) | 类型 | 说明 |
|--------|------------------|----------------------|------|------|
| FileMode | `LOG_FILE_MODE` | `COSY_LOG_FILE_MODE` | string | 日志文件的权限，例如 `0640` |
| ShowSQLValues | `LOG_SHOW_SQL_VALUES` | `COSY_LOG_SHOW_SQL_VALUES` | bool | release 模式下 SQL 日志是否显示参数值，默认 false |
| FlushTimeoutSeconds | `SLS_FLUSH_TIMEOUT_SECONDS` | `COSY_SLS_FLUSH_TIMEOUT_SECONDS` | int | 退出时等待 SLS 日志发送完成的最长时间，默认 5 秒 |

### LogIntake 配置段

配置段名是 `log_intake`，所以前缀是 `LOG_INTAKE_`。各项含义见 [日志直写配置](./log-intake)。

| 配置项 | 环境变量 (无前缀) | 环境变量 (前缀: COSY_) | 类型 | 默认值 |
|--------|------------------|----------------------|------|------|
| URL | `LOG_INTAKE_URL` | `COSY_LOG_INTAKE_URL` | string | 空 |
| Token | `LOG_INTAKE_TOKEN` | `COSY_LOG_INTAKE_TOKEN` | string | 空 |
| APILogStoreID | `LOG_INTAKE_API_LOG_STORE_ID` | `COSY_LOG_INTAKE_API_LOG_STORE_ID` | string | 空 |
| DefaultLogStoreID | `LOG_INTAKE_DEFAULT_LOG_STORE_ID` | `COSY_LOG_INTAKE_DEFAULT_LOG_STORE_ID` | string | 空 |
| Service | `LOG_INTAKE_SERVICE` | `COSY_LOG_INTAKE_SERVICE` | string | 空 |
| Version | `LOG_INTAKE_VERSION` | `COSY_LOG_INTAKE_VERSION` | string | 空 |
| Source | `LOG_INTAKE_SOURCE` | `COSY_LOG_INTAKE_SOURCE` | string | 主机名 |
| SpoolDir | `LOG_INTAKE_SPOOL_DIR` | `COSY_LOG_INTAKE_SPOOL_DIR` | string | 空（不落盘） |
| MaxQueueBytes | `LOG_INTAKE_MAX_QUEUE_BYTES` | `COSY_LOG_INTAKE_MAX_QUEUE_BYTES` | int64 | 0（32 MiB） |
| MaxSpoolBytes | `LOG_INTAKE_MAX_SPOOL_BYTES` | `COSY_LOG_INTAKE_MAX_SPOOL_BYTES` | int64 | 0（512 MiB） |
| FlushTimeoutSeconds | `LOG_INTAKE_FLUSH_TIMEOUT_SECONDS` | `COSY_LOG_INTAKE_FLUSH_TIMEOUT_SECONDS` | int | 0（5 秒） |

## 使用示例

### 开发环境

```bash
# 开发环境配置
export COSY_SERVER_HOST="localhost"
export COSY_SERVER_PORT=8080
export COSY_SERVER_RUN_MODE="debug"
export COSY_DATABASE_HOST="localhost"
export COSY_DATABASE_USER="dev_user"
export COSY_DATABASE_PASSWORD="dev_password"
```

### 生产环境

```bash
# 生产环境配置
export COSY_SERVER_HOST="0.0.0.0"
export COSY_SERVER_PORT=80
export COSY_SERVER_RUN_MODE="release"
export COSY_SERVER_ENABLE_HTTPS=true
export COSY_DATABASE_HOST="prod-db.example.com"
export COSY_DATABASE_USER="prod_user"
export COSY_DATABASE_PASSWORD="secure_production_password"
export COSY_REDIS_ADDR="redis-cluster.example.com:6379"
export COSY_REDIS_PASSWORD="redis_production_password"
```

### Docker 环境

在 Docker Compose 中使用：

```yaml
version: '3.8'
services:
  app:
    image: myapp:latest
    environment:
      - COSY_SERVER_HOST=0.0.0.0
      - COSY_SERVER_PORT=8080
      - COSY_DATABASE_HOST=postgres
      - COSY_DATABASE_USER=myuser
      - COSY_DATABASE_PASSWORD=mypassword
      - COSY_REDIS_ADDR=redis:6379
    ports:
      - "8080:8080"
    depends_on:
      - postgres
      - redis

  postgres:
    image: postgres:13
    environment:
      POSTGRES_USER: myuser
      POSTGRES_PASSWORD: mypassword
      POSTGRES_DB: mydb

  redis:
    image: redis:6-alpine
```

## 数据类型转换

环境变量值会自动转换为相应的 Go 类型：

- **字符串**：直接使用
- **整数**：自动解析为 int
- **布尔值**：支持 `true`/`false`、`1`/`0`
- **浮点数**：自动解析为 float64

示例：
```bash
export COSY_SERVER_PORT=8080        # 转换为 int
export COSY_SERVER_ENABLE_HTTPS=true # 转换为 bool
export COSY_APP_PAGE_SIZE=20         # 转换为 int
```

## 配置优先级

配置的加载优先级为：

1. **环境变量**（最高优先级）
2. **配置文件**（INI、TOML、YAML 或 JSON）

这意味着环境变量总是会覆盖配置文件中的相同设置。

## 在 Kubernetes 中使用

Kubernetes 会为命名空间里的每个 Service 注入一组环境变量，名称由 Service 名决定。例如有一个名为 `server` 的 Service 时，容器里会出现 `SERVER_PORT=tcp://10.96.0.12:80`，与未设置前缀时 `Port` 的变量名相同。

自 v1.38.0 起，名称以 `_PORT` 结尾且值以 `tcp://`、`udp://` 或 `sctp://` 开头的变量会被忽略，并在日志里给出提示。此前这会让应用启动失败。

仍然建议通过 `settings.SetEnvPrefix()` 设置前缀，或者在 Pod 上设置 `enableServiceLinks: false`，从根本上避免重名。

## 注意事项

1. **命名规范**：环境变量名必须使用大写字母和下划线
2. **前缀设置**：必须在 `settings.Init()` 之前调用 `settings.SetEnvPrefix()`
3. **类型安全**：确保环境变量值的格式正确，否则会导致解析错误
4. **敏感信息**：将密码、密钥等敏感信息放在环境变量中，而不是配置文件中
5. **不会写回文件**：自 v1.38.0 起，`settings.Save()` 不会把来自环境变量的值写进配置文件，详见[热更新](./update#来自环境变量的值)

## 最佳实践

1. **使用前缀**：为避免环境变量名冲突，建议设置应用程序特定的前缀
2. **分层配置**：基础配置放在配置文件中，环境特定和敏感配置通过环境变量提供
3. **文档化**：在项目 README 中列出所有支持的环境变量
4. **验证**：在应用启动时验证必需的环境变量是否已设置
