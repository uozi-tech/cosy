# 调试功能

Cosy 框架从 v1.26.0 版本开始提供内置的调试功能，可以帮助开发者实时监控应用程序的运行状态。

## 功能特性

- **Goroutine 监控**：实时查看当前活跃的 goroutine 及其历史记录
- **请求监控**：追踪 HTTP 请求的生命周期和处理状态
- **内存分析**：查看堆内存使用情况和性能分析
- **WebSocket 实时监控**：通过 WebSocket 连接获取实时系统状态
- **Web UI 界面**：提供友好的可视化调试界面
- **系统信息**：查看操作系统、Go 版本、CPU 核心数、内存占用和 GC 次数

## 版本要求

::: warning 版本要求
该功能仅在 v1.26.0 及以上版本中提供。请确保您使用的是最新版本的 Cosy 框架。
:::

```shell
go get -u github.com/uozi-tech/cosy@latest
```

## 快速开始

### 1. 在路由中注册调试功能

在您的业务路由逻辑中注册调试路由：

```go
package router

import (
    "github.com/gin-gonic/gin"
    "github.com/uozi-tech/cosy"
    "github.com/uozi-tech/cosy/debug"
)

func InitRouter() {
    r := cosy.GetEngine()

    // 可以添加自定义认证中间件
    debugGroup := r.Group("/api", authMiddleware())
    
    // 注册调试路由，并开始采集数据
    debug.InitRouter(debugGroup)
}
```

自 `v1.38.0` 起，数据采集从调用 `debug.InitRouter` 时开始，只导入 `debug` 包不再采集任何数据。需要自定义采集配置时，在 `debug.InitRouter` 之前调用 `debug.InitDebugSystem(config)`。

#### 在 release 模式下使用

自 `v1.38.0` 起，`Server.RunMode` 为 `release` 时，`debug.InitRouter` 默认既不注册路由也不采集数据，访问调试界面会得到 404。确实需要在生产环境使用时，请显式开启，并务必配置认证：

```go
debug.InitRouter(debugGroup, debug.WithReleaseMode())
```

#### WebSocket 的来源限制

自 `v1.38.0` 起，`GET /debug/ws` 只接受同源页面发起的连接，其他来源返回 403。不带 `Origin` 请求头的非浏览器客户端不受影响。

需要从其他域名的页面连接时，用 `debug.WithOriginPatterns` 列出允许的来源：

```go
debug.InitRouter(debugGroup, debug.WithOriginPatterns("admin.example.com", "https://*.example.org"))
```

规则不含协议时只匹配主机（含端口），含 `://` 时匹配「协议://主机」，`*` 为通配符。请不要使用能匹配任意来源的规则，否则任何网页都可以借用访问者的登录状态读取调试数据。

同源的判断依据是 `Origin` 与请求的 `Host` 相同。如果反向代理或前端开发服务器改写了 `Host`，Web UI 会一直显示「未连接」，数据改为每 30 秒刷新一次。此时请让代理保留原始的 `Host`（Nginx 中为 `proxy_set_header Host $http_host;`），或者把页面的来源加入上面的列表。

### 2. 访问 Web UI

启动应用后，您可以通过以下地址访问调试界面：

```
http://localhost:8080/api/debug/ui/
```

自 `v1.38.0` 起，Web UI 的文件带有 `Content-Security-Policy` 和 `X-Frame-Options` 响应头：页面不执行内联脚本，并且只能被同源的页面用 iframe 嵌入。

## API 端点

调试功能提供了丰富的 REST API 端点：

### 系统信息
- `GET /debug/system` - 获取系统运行时信息

### Goroutine 监控
- `GET /debug/goroutines` - 获取所有 goroutine 信息
- `GET /debug/goroutine/:id` - 获取特定 goroutine 详情
- `GET /debug/goroutines/history` - 获取 goroutine 历史记录
- `GET /debug/goroutines/active` - 获取当前活跃的 goroutine

ID 以 `runtime-` 开头的是 Go 运行时中的 goroutine。自 `v1.38.0` 起，它们在每次请求时现场读取，不再保留：`/debug/goroutines/active` 和 `/debug/monitor` 只包含仍在运行的 goroutine；goroutine 结束后再查询详情，得到的是状态为 `completed` 的提示信息，没有调用栈。

### 请求监控
- `GET /debug/requests` - 获取所有请求信息
- `GET /debug/request/:id` - 获取特定请求详情
- `GET /debug/requests/history` - 获取请求历史记录
- `GET /debug/requests/active` - 获取当前活跃的请求
- `POST /debug/requests/search` - 搜索请求记录

### 实时监控
- `GET /debug/ws` - WebSocket 连接，用于实时数据推送
- `GET /debug/stats` - 获取监控统计信息
- `GET /debug/connections` - 获取 WebSocket 连接信息
- `GET /debug/monitor` - 获取统一监控数据

### 性能分析
- `GET /debug/heap` - 获取堆内存分析
- `GET /debug/pprof/*` - 标准 Go pprof 分析端点

## kernel.Run 用法

`kernel.Run` 是与调试系统集成的 Goroutine 跟踪和会话日志管理功能，所有通过 `kernel.Run` 启动的 Goroutine 都会被自动跟踪和监控。

### 基本用法

```go
import (
    "context"
    "github.com/uozi-tech/cosy/kernel"
    "github.com/uozi-tech/cosy/logger"
)

// 同步执行
kernel.Run(ctx, "task-name", func(ctx context.Context) {
    sessionLogger := logger.NewSessionLogger(ctx)
    sessionLogger.Info("任务执行")
    // 业务逻辑...
})

// 异步执行
go kernel.Run(ctx, "async-task", func(ctx context.Context) {
    sessionLogger := logger.NewSessionLogger(ctx)
    sessionLogger.Info("异步任务执行")
    // 业务逻辑...
})
```

### 与调试系统的集成

- **自动跟踪**: 所有 `kernel.Run` 启动的 Goroutine 都会出现在调试界面中
- **状态监控**: 实时显示 Goroutine 的运行状态（running, completed, failed）
- **会话日志**: 每个 Goroutine 的日志都会被单独记录和展示
- **栈跟踪**: 提供完整的调用栈信息，排除框架噪音
- **生命周期**: 完整记录从启动到完成的整个生命周期
- **历史记录**: 已结束的 Goroutine 保留 30 分钟。自 `v1.38.0` 起最多保留最近的 1000 条，超出时丢弃最早的记录

### 最佳实践

```go
// 为 Goroutine 提供有意义的名称
kernel.Run(ctx, "user-notification-sender", func(ctx context.Context) {
    sessionLogger := logger.NewSessionLogger(ctx)
    sessionLogger.Info("开始发送用户通知", logger.Field("user_id", userID))
    
    // 业务逻辑
    if err := sendNotification(userID); err != nil {
        sessionLogger.Error("发送通知失败", logger.Field("error", err))
        return
    }
    
    sessionLogger.Info("用户通知发送完成")
})
```

通过调试界面的 Goroutine 监控页面，您可以：
- 查看所有活跃的 `kernel.Run` Goroutine
- 监控 Goroutine 的执行历史
- 查看每个 Goroutine 的详细日志
- 分析 Goroutine 的性能和错误信息

## 安全注意事项

::: danger 安全警告
调试功能会暴露应用程序的内部状态和敏感信息。在生产环境中使用时，请务必：

1. 添加适当的认证和授权中间件
2. 限制访问 IP 范围
3. 使用 HTTPS 连接
4. 定期审计访问日志
:::

### 添加认证中间件示例

内置的 Web UI 由浏览器直接打开，它发出的请求（页面、API 和 WebSocket）不会带 `Authorization: Bearer ...` 这类自定义凭据，只有浏览器自动附带的凭据才能让整个界面正常工作。因此请用 Cookie 认证，只检查 `Authorization` 请求头会让 Web UI 无法使用：

```go
func authMiddleware() gin.HandlerFunc {
    return func(c *gin.Context) {
        // 检查用户身份验证
        token, err := c.Cookie("session")
        if err != nil || !isValidToken(token) {
            c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
            return
        }
        
        // 检查用户权限
        if !hasDebugPermission(token) {
            c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Forbidden"})
            return
        }
        
        c.Next()
    }
}
```

登录接口写入这个 Cookie 时，请设置 `HttpOnly`、`Secure` 和 `SameSite`：

```go
c.SetSameSite(http.SameSiteStrictMode)
c.SetCookie("session", token, 3600, "/", "", true, true)
```
