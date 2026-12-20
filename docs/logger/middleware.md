# 日志中间件 (Middleware)

日志中间件为您的 Gin 应用提供自动的请求审计和日志记录功能，与阿里云 SLS 集成实现完整的请求链路追踪。

## 功能特性

- 🔄 **自动请求追踪**：为每个请求生成唯一 ID
- 📝 **完整审计记录**：记录请求和响应的详细信息
- 🌐 **WebSocket 支持**：智能处理 WebSocket 连接
- 📊 **SQL 日志集成**：自动收集和关联 SQL 执行日志
- ⚡ **异步处理**：后台异步发送日志，不影响请求性能
- 🔗 **上下文传递**：在整个请求生命周期中传递日志上下文
- 🔒 **默认脱敏**：密码、令牌等凭证在记录送出前遮盖

## 快速开始

### 基本使用

```go
import (
    "github.com/gin-gonic/gin"
    "github.com/uozi-tech/cosy/logger"
)

func main() {
    r := gin.New()

    // 添加审计中间件
    r.Use(logger.AuditMiddleware(nil))

    r.GET("/api/users", func(c *gin.Context) {
        c.JSON(200, gin.H{"message": "success"})
    })

    r.Run(":8080")
}
```

### 自定义日志处理

```go
func main() {
    r := gin.New()

    // 自定义日志处理器
    customHandler := func(c *gin.Context, logMap map[string]string) {
        // 在这里可以对日志数据进行自定义处理
        fmt.Printf("Request from IP: %s to URL: %s\n",
            logMap["ip"],
            logMap["req_url"])

        // 可以添加自定义字段
        if userID := c.GetHeader("X-User-ID"); userID != "" {
            logMap["user_id"] = userID
        }
    }

    r.Use(logger.AuditMiddleware(customHandler))

    // 其他路由...
    r.Run(":8080")
}
```

## API 参考

### AuditMiddleware

```go
func AuditMiddleware(logMapHandler func(*gin.Context, map[string]string)) gin.HandlerFunc
```

创建审计中间件实例。

**参数：**
- `logMapHandler`: 可选的自定义日志处理器函数，接收 Gin 上下文和日志映射，可以为 `nil`

处理器拿到的 `logMap` 已经[脱敏](#脱敏)，它对 `logMap` 的修改会进入所有去向。处理器 panic 时记录仍会送出，但 `req_body`、`resp_body`、`session_logs` 会被移除，因为处理器可能还没来得及隐藏其中的内容。

**返回：**
- `gin.HandlerFunc`: Gin 中间件函数

### SkipAuditMiddleware / SkipAuditBodyMiddleware

```go
// 整条请求不审计
r.GET("/healthz", logger.SkipAuditMiddleware(), handler)

// 仍然审计，但不记录请求体和响应体（自 v1.38.0 起）
r.POST("/secrets", logger.SkipAuditBodyMiddleware(), handler)
```

两者都挂在路由或路由组上，并放在其他中间件之前。

## 脱敏

自 v1.38.0 起，审计记录在交给 `logMapHandler` 和任何去向（调试面板、SLS、日志直写、自定义去向）之前，先把下列内容的值换成 `[REDACTED]`（URL 和表单中是编码后的 `%5BREDACTED%5D`）：

- 请求头和响应头中的 `Authorization`、`Proxy-Authorization`、`Cookie`、`Set-Cookie`
- 名称包含 `password`、`token` 或 `secret`（不区分大小写）的请求头、响应头、查询参数、表单字段和 JSON 字段。嵌套的对象和数组、JSON 字符串中的 JSON、URL 中的参数，以及超长被截断的内容也会处理；字段的值是对象或数组时整体替换

可以在启动服务前扩展或替换规则：

```go
rules := logger.DefaultAuditMaskRules()
rules.Headers = append(rules.Headers, "X-Session-Id")     // 总是遮盖的请求头、响应头
rules.Contains = append(rules.Contains, "id_number")      // 名称包含即遮盖
rules.Exclude = append(rules.Exclude, "max_tokens")       // 完整名称，不按 Contains 遮盖
logger.SetAuditMaskRules(rules)

// 不做内置脱敏，完全由 logMapHandler 处理
logger.SetAuditMaskRules(logger.AuditMaskRules{})
```

只按名称识别，以下内容不会遮盖，需要时在 `logMapHandler` 中处理，或用 `SkipAuditBodyMiddleware` 关闭该路由的请求体和响应体：

- XML、GraphQL 语句和其他纯文本中的值
- URL 路径中的参数，例如 `/reset/:token`
- `session_logs`，即业务代码写入的会话日志和 SQL。SQL 的参数值见 [GORM 日志](./gorm-integration#参数值)

::: warning 从 v1.37 及更早版本升级
- 名称里含 `token` 的普通字段也会被遮盖，例如 `max_tokens`、`token_count`。需要保留的请加入 `Exclude`
- 已在 `logMapHandler` 中自行脱敏的项目不需要改动，处理器照常运行，只是拿到的值已经遮盖。依赖原始值的处理器（例如从 `logMap["req_header"]` 里解析令牌）请改为从 `c` 读取，`c.GetHeader` 返回的仍是原值
:::

## 上下文键常量

中间件提供以下上下文键用于跨请求传递数据：

```go
const (
    CosyLogBufferKey = "cosy_log_buffer"   // 日志缓冲区
    CosyRequestIDKey = "cosy_request_id"   // 请求 ID
    CosySkipAuditKey = "cosy_skip_audit"   // 为 true 时不审计
    CosySkipAuditBodyKey = "cosy_skip_audit_body" // 为 true 时不记录请求体和响应体
)
```

### 使用上下文数据

```go
func SomeHandler(c *gin.Context) {
    // 获取请求 ID
    requestID, exists := c.Get(logger.CosyRequestIDKey)
    if exists {
        fmt.Printf("Current request ID: %s\n", requestID.(string))
    }

    // 获取日志缓冲区（用于添加自定义日志）
    logBufferInterface, exists := c.Get(logger.CosyLogBufferKey)
    if exists {
        logBuffer := logBufferInterface.(*logger.LogBuffer)
        // 可以向日志缓冲区添加自定义日志项
    }
}
```

## 记录的数据字段

中间件自动记录以下数据字段：

| 字段 | 类型 | 描述 |
|------|------|------|
| `request_id` | string | 唯一请求标识符 |
| `ip` | string | 客户端 IP 地址 |
| `req_url` | string | 请求 URL |
| `req_method` | string | HTTP 请求方法 |
| `req_header` | string | 请求头（JSON 格式） |
| `req_body` | string | 请求体内容 |
| `resp_header` | string | 响应头（JSON 格式） |
| `resp_status_code` | string | HTTP 响应状态码 |
| `resp_body` | string | 响应体内容 |
| `latency` | string | 请求处理延迟 |
| `session_logs` | string | 会话期间的日志（JSON 格式） |
| `is_websocket` | string | 是否为 WebSocket 连接 |

请求体和响应体各记录前 64 KiB，没有记录的部分有标记：

| 标记 | 含义 |
|------|------|
| 以 ` [truncated]` 结尾 | 超过 64 KiB，后面的内容没有记录 |
| `[body skipped: {Content-Type}]` | 请求体不是文本类型 |
| `[body skipped: Content-Encoding {编码}]` | 内容经过压缩，无法脱敏（自 v1.38.0 起） |
| `[body skipped: turned off for this route]` | 该路由使用了 `SkipAuditBodyMiddleware`（自 v1.38.0 起） |
| 以 ` [handler panicked]` 结尾 | 处理请求时发生 panic（自 v1.38.0 起） |

自 v1.38.0 起，处理函数 panic 的请求也有审计记录。此时恢复中间件还没有写响应，状态码记为 `500`。

## WebSocket 支持

中间件智能检测 WebSocket 升级请求：

```go
// WebSocket 检测逻辑
func isWebSocketUpgrade(c *gin.Context) bool {
    return strings.Contains(strings.ToLower(c.GetHeader("Connection")), "upgrade") &&
        strings.ToLower(c.GetHeader("Upgrade")) == "websocket"
}
```

- 带有升级请求头时，`is_websocket` 字段为 `true`
- 连接被接管（握手成功）后，响应体标记为 `[WebSocket Connection Established]`

自 v1.38.0 起，只带升级请求头、实际没有升级的请求与普通请求一样记录请求体和响应体，不再因为请求头而跳过。

## 配置要求

使用审计中间件需要正确配置 SLS：

```ini
[sls]
AccessKeyId = your_access_key_id
AccessKeySecret = your_access_key_secret
EndPoint = your_sls_endpoint
ProjectName = your_project_name
APILogStoreName = your_api_logstore_name
DefaultLogStoreName = your_default_logstore_name
Source = your_application_name
```

## 使用示例

### 完整示例

```go
package main

import (
    "github.com/gin-gonic/gin"
    "github.com/uozi-tech/cosy/logger"
    "github.com/uozi-tech/cosy/settings"
    "net/http"
)

func main() {
    // 初始化设置
    settings.Init("app.ini")

    r := gin.New()

    // 添加审计中间件
    r.Use(logger.AuditMiddleware(func(c *gin.Context, logMap map[string]string) {
        // 添加用户信息
        if userID := c.GetString("user_id"); userID != "" {
            logMap["user_id"] = userID
        }

        // 添加业务标识
        logMap["business_type"] = "api"
    }))

    // API 路由
    r.GET("/api/users/:id", func(c *gin.Context) {
        userID := c.Param("id")

        // 使用会话日志记录业务逻辑
        sessionLogger := logger.NewSessionLogger(c)
        sessionLogger.Info("查询用户信息", userID)

        // 模拟业务逻辑
        c.JSON(http.StatusOK, gin.H{
            "id":   userID,
            "name": "User " + userID,
        })
    })

    r.Run(":8080")
}
```

## 注意事项

1. **SLS 配置**：确保 SLS 配置正确，否则中间件会跳过日志记录
2. **内存使用**：大量请求时注意响应体缓冲的内存占用
3. **WebSocket 处理**：WebSocket 连接会进行特殊处理，不会影响握手
4. **异常处理**：异步发送日志时的异常会被捕获和记录
5. **性能影响**：虽然采用异步发送，但大量并发时仍需注意性能

## 最佳实践

1. **合理使用自定义处理器**：避免在处理器中执行耗时操作
2. **敏感信息过滤**：默认[脱敏](#脱敏)只认识凭证类字段，证件号、手机号等业务敏感信息请扩展规则或在自定义处理器中过滤
3. **错误处理**：妥善处理网络和 SLS 服务异常
4. **日志级别控制**：在生产环境中适当控制日志详细程度
5. **监控告警**：对日志发送失败设置监控告警
