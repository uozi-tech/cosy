# SLS 集成 (SLS Integration)

SLS（Simple Log Service）集成为 Cosy 框架提供了与阿里云日志服务的无缝对接能力，实现日志的统一收集、存储和分析。

不经 SLS、直接写 log-store 的方式见 [日志直写](./log-intake)，两者可以同时配置。

## 功能特性

- 🌐 **云端存储**：日志自动上传到阿里云 SLS，实现集中化管理
- 🔄 **异步发送**：采用 Producer 模式异步发送，不影响应用性能
- 📊 **结构化日志**：支持 JSON 格式的结构化日志存储
- 🏷️ **自动标签**：为日志自动添加类型标签和源标识
- 🔧 **可配置**：支持灵活的配置和自定义
- 📈 **可扩展**：支持自定义日志处理和扩展

## 配置要求

### 基本配置

在 `app.ini` 或环境变量中配置 SLS 相关参数：

```ini
[sls]
AccessKeyId = LTAI5tFxxxxxxxxxxxxxx
AccessKeySecret = xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
EndPoint = cn-hangzhou.log.aliyuncs.com
ProjectName = my-project
APILogStoreName = my-api-logstore
DefaultLogStoreName = my-default-logstore
Source = my-application
```

### 配置参数说明

| 参数 | 类型 | 必填 | 描述 |
|------|------|------|------|
| `AccessKeyId` | string | ✅ | 阿里云访问密钥 ID |
| `AccessKeySecret` | string | ✅ | 阿里云访问密钥 Secret |
| `EndPoint` | string | ✅ | SLS 服务端点 |
| `ProjectName` | string | ✅ | SLS 项目名称 |
| `APILogStoreName` | string | ✅ | API 日志库名称 |
| `DefaultLogStoreName` | string | ✅ | 默认日志库名称 |
| `Source` | string | ❌ | 日志来源标识 |
| `FlushTimeoutSeconds` | int | ❌ | `logger.Sync` 最多用多少秒发完剩余日志，默认 5，自 v1.38.0 起可用，环境变量为 `SLS_FLUSH_TIMEOUT_SECONDS` |

## 快速开始

### 初始化 SLS

使用 `cosy.Boot` 的项目配置好 `[sls]` 即可，不需要写代码。只使用 Logger 的项目：

```go
import (
    "context"
    "github.com/uozi-tech/cosy/logger"
    "github.com/uozi-tech/cosy/settings"
)

func main() {
    // 初始化配置
    settings.Init("app.ini")

    // 运行日志
    logger.Init(settings.ServerSettings.RunMode)
    // 最后执行：发完剩余日志并关闭
    defer logger.Sync()

    // 审计日志
    if err := logger.InitAuditSLSProducer(context.Background()); err != nil {
        logger.Warnf("初始化审计日志失败: %v", err)
    }

    // 其他应用逻辑...
}
```

### 基本使用

```go
import (
    "github.com/gin-gonic/gin"
    "github.com/uozi-tech/cosy/logger"
)

func main() {
    r := gin.New()

    // 添加审计中间件（自动启用 SLS 集成）
    r.Use(logger.AuditMiddleware(nil))

    r.GET("/api/test", func(c *gin.Context) {
        // 使用会话日志（自动集成到 SLS）
        sessionLogger := logger.NewSessionLogger(c)
        sessionLogger.Info("处理测试请求")

        c.JSON(http.StatusOK, gin.H{"message": "success"})
    })

    r.Run(":8080")
}
```

## API 参考

### InitAuditSLSProducer

```go
func InitAuditSLSProducer(ctx context.Context) error
```

初始化审计日志的发送端，需要在 `logger.Init` 之后调用。

自 v1.38.0 起，`ctx` 取消时不再关闭发送端，改由 `logger.Sync` 关闭：收到退出信号后服务器还要处理完手上的请求，这些请求的审计记录也要发出。自行调用 `InitAuditSLSProducer` 的项目必须在服务器停止后调用 `logger.Sync()`。

### 日志缓冲区

日志缓冲区用于在单个请求中收集多个日志项。详细文档请参见 [LogBuffer 文档](./log-buffer.md)。

## 数据结构

日志相关的数据结构（LogBuffer 和 LogItem）已移至独立模块。详见 [LogBuffer 文档](./log-buffer.md)。

## 配置详解

### 发送与丢弃

运行日志和审计日志各有一个发送端，写日志只是把它放进内存队列，由后台批量发送：

| 项目 | 行为 |
|------|------|
| 攒批 | 满 4096 条、约 5 MiB，或每 200 毫秒发送一次；SLS 单次请求的上限是 10 MB |
| 队列上限 | 每个发送端 65536 条、100 MiB |
| 队列已满 | 丢弃新日志并计数，不阻塞调用方 |
| 500、502、503 | 重试 3 次，仍失败则丢弃这一批并计数 |
| 其他错误 | 丢弃这一批并计数 |
| 单条日志超过请求上限 | 丢弃并计数 |
| 退出 | `logger.Sync` 在 `FlushTimeoutSeconds` 内尽量发完，剩下的丢弃并计数 |

有日志被丢弃时，控制台和日志文件中会出现 `sls producer dropped logs`，带有数量和最近一次的原因，最多每 10 秒一条。发送端自己的错误不会写入 SLS。

自 v1.38.0 起按上表运行。v1.37 及更早版本在队列已满时阻塞写日志的请求，SLS 持续不可用时会让整个服务停止响应。

直接使用 `sls` 包的项目需要注意：`Producer.SendLog` 不再阻塞，队列已满时返回 `sls.ErrQueueFull`，该条日志已经丢弃，需要可靠投递的请自行重试。`ProducerConfig` 的 `MaxBatchBytes`、`MaxQueueBytes` 调整上限，`Producer.Dropped()` 返回丢弃的数量，`Producer.Close(ctx)` 是有时间限制的 `SafeClose()`。

## 使用示例

### 完整应用示例

```go
package main

import (
    "context"
    "net/http"
    "os"
    "os/signal"
    "syscall"
    "time"

    "github.com/gin-gonic/gin"
    "github.com/uozi-tech/cosy/logger"
    "github.com/uozi-tech/cosy/settings"
)

func main() {
    // 初始化配置
    settings.Init("app.ini")

    // 初始化日志
    logger.Init(settings.ServerSettings.RunMode)
    if err := logger.InitAuditSLSProducer(context.Background()); err != nil {
        logger.Warnf("初始化审计日志失败: %v", err)
    }

    // 创建 Gin 应用
    r := gin.New()

    // 添加审计中间件
    r.Use(logger.AuditMiddleware(func(c *gin.Context, logMap map[string]string) {
        // 添加应用标识
        logMap["app_name"] = "my-api-server"
        logMap["app_version"] = "1.0.0"

        // 添加用户信息
        if userID := c.GetHeader("X-User-ID"); userID != "" {
            logMap["user_id"] = userID
        }
    }))

    // API 路由
    r.GET("/api/orders", getOrdersHandler)
    r.POST("/api/orders", createOrderHandler)

    // 启动服务器
    srv := &http.Server{Addr: ":8080", Handler: r}
    go func() { _ = srv.ListenAndServe() }()

    // 优雅关闭
    quit := make(chan os.Signal, 1)
    signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
    <-quit

    // 先处理完手上的请求，再发完剩余日志
    ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
    defer cancel()
    _ = srv.Shutdown(ctx)
    logger.Sync()
}

func getOrdersHandler(c *gin.Context) {
    sessionLogger := logger.NewSessionLogger(c)
    sessionLogger.Info("查询订单列表")

    // 模拟查询逻辑
    orders := []map[string]any{
        {"id": 1, "amount": 100.0},
        {"id": 2, "amount": 200.0},
    }

    sessionLogger.Info("查询完成，返回订单", len(orders))
    c.JSON(200, gin.H{"orders": orders})
}

func createOrderHandler(c *gin.Context) {
    sessionLogger := logger.NewSessionLogger(c)
    sessionLogger.Info("创建新订单")

    var order map[string]any
    if err := c.ShouldBindJSON(&order); err != nil {
        sessionLogger.Error("请求参数错误:", err)
        c.JSON(400, gin.H{"error": "invalid request"})
        return
    }

    sessionLogger.Debug("订单数据:", order)

    // 模拟订单创建
    orderID := time.Now().Unix()
    order["id"] = orderID

    sessionLogger.Info("订单创建成功", orderID)
    c.JSON(201, order)
}
```

### 自定义日志处理

```go
func CustomLogHandler(c *gin.Context, logMap map[string]string) {
    // 添加业务相关字段
    logMap["business_type"] = "ecommerce"
    logMap["service_name"] = "order-service"

    // 添加链路追踪信息
    if traceID := c.GetHeader("X-Trace-ID"); traceID != "" {
        logMap["trace_id"] = traceID
    }

    // 添加地理位置信息
    if region := c.GetHeader("X-Region"); region != "" {
        logMap["region"] = region
    }

    // 密码、令牌等已默认遮盖，这里处理业务自己的敏感信息
    if strings.Contains(logMap["req_url"], "/identity/") {
        logMap["req_body"] = "[REDACTED]"
    }

    // 根据状态码添加告警标签
    if statusCode := logMap["resp_status_code"]; statusCode >= "400" {
        logMap["alert_level"] = "warning"
        if statusCode >= "500" {
            logMap["alert_level"] = "error"
        }
    }
}
```

## 注意事项

1. **网络依赖**：需要稳定的网络连接到阿里云
2. **权限配置**：启动时会检查 LogStore 和索引，所需权限见 [LogStore 和索引管理](./sls-logstore-management#权限要求)
3. **配额限制**：注意 SLS 的读写配额限制
4. **数据安全**：审计记录默认[脱敏](./middleware#脱敏)，业务敏感信息需要自行处理
5. **成本控制**：大量日志会产生存储和流量费用

## 最佳实践

1. **优雅退出**：服务器停止后再调用 `logger.Sync()`
2. **监控告警**：对控制台或日志文件中的 `sls producer dropped logs` 设置告警
3. **保留本地日志**：同时开启文件日志，SLS 不可用时仍有记录
4. **数据治理**：定期清理过期日志，控制存储成本
5. **安全防护**：保护 AccessKey 安全，定期轮转
6. **性能测试**：在生产环境部署前进行充分的性能测试
