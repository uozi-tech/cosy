# 定义路由

使用 `cosy.GetEngine()` 获取 `*gin.Engine`，然后使用 `Group` 方法定义路由组，可以在中间件中实现鉴权。

```go
package router

import (
	"github.com/uozi-tech/cosy"
)

func InitRouter() {
	r := cosy.GetEngine()

	g := r.Group("/api/admin", authRequired(), adminRequired())
	{
		// user
		admin.InitUserRouter(g)
	}
}
```

## 内置中间件

Cosy 创建的 `*gin.Engine` 已经包含以下处理：

- **panic 恢复**：处理函数发生 panic 时返回 500，完整的调用栈写入日志。自 v1.38.0 起，`release` 模式下响应固定为 `{"message": "Server Error"}`，不再包含 panic 的内容；其他模式下仍然返回。
- **请求体大小限制**：见[设置 · 请求体大小限制](../settings/start#请求体大小限制)。
- **客户端 IP**：`c.ClientIP()` 默认不采用 `X-Forwarded-For` 等请求头。部署在反向代理之后时需要设置 `TrustedProxies`，见[设置 · 反向代理与客户端 IP](../settings/start#反向代理与客户端-ip)。
