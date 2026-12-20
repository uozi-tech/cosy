# Sandbox

Sandbox 是 Cosy 的优化测试方案，可以有效简化您的测试代码，提高测试效率。

在 Sandbox 实例中，我们会自动完成测试环境的准备工作，例如：
 - 初始化数据库，配置一个随机的表前缀避免多个测试运行时出现数据表冲突
 - 迁移表结构
 - 连接 Redis（如有）
 - 在测试结束后清理测试环境，包括删除表和 Redis Keys <sup>[1]</sup>。

自 `v1.38.0` 起：
 - 清理在下一个实例开始之前完成，并且只删除带有本实例前缀的表和 Redis Keys，即使测试中修改或重新加载了设置。因此可以在同一进程中并行使用多个实例，它们会依次运行。
 - SQLite 数据库也会清理；没有配置 Redis 时跳过 Redis 的清理（此前会 panic）。
 - 通过 `cosy.RegisterMigration` 注册的迁移记录在带有本实例前缀的表中，每个实例都会执行一遍这些迁移。此前记录在公共的 `migrations` 表中：迁移只会在第一次测试时执行，而且使用同一个数据库的应用会误以为迁移已经执行过。如果本地数据库中的 `migrations` 表是由测试写入的，请检查并删除多余的记录。
 - 测试结束时会停止定时任务，并取消 `instance.Context()`，通过 `cosy.RegisterGoroutine` 注册的函数应当随之退出。

::: warning 固定表名的模型
定义了 `TableName()` 方法的模型不使用表前缀，Sandbox 无法隔离它们：测试会直接读写数据库中的同名表，测试数据也不会被清理。Sandbox 会为每个这样的模型输出一条警告。请不要在存有重要数据的数据库上运行这类测试。
:::

示例代码如下，我们先新建一个示例，然后注册模型，最后在 Run 函数中编写您的测试用例。

```go
package cosy

import (
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
	"testing"
)

func TestSandbox(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").
		RegisterModels(User{}).
		Run(func(instance *sandbox.Instance) {
			r := router.GetEngine()
			g := r.Group("/")
			Api[User]("users").InitRouter(g)

      resp, err = c.Get("/users/1")
      if err != nil {
          t.Error(err)
          return
      }

			var user User
			err = resp.To(&user)
      if err != nil {
          t.Error(err)
          return
      }
      assert.Equal(t, http.StatusOK, resp.StatusCode)
      assert.Equal(t, uint64(1), user.ID)
		})
}
```

## 允许使用的数据库

Sandbox 会在数据库中创建和删除表，测试代码也可能执行任意操作。自 `v1.38.0` 起，使用 MySQL 或 PostgreSQL 时，如果配置的数据库可能是生产数据库，`Run` 会在连接之前 panic。满足以下任意一项即可正常使用：

 - 数据库在本机：`localhost`、`127.0.0.1` 等回环地址、Unix socket 或 `host.docker.internal`，数据库名称不限
 - 主机名不含域名，例如 Docker Compose 或 CI 中的服务名 `mysql`、`postgres`
 - 数据库名称中有以 `test` 开头的单词，例如 `my_app_test`、`test-2`、`testing`
 - 在配置文件中明确允许：

```ini
[cosy_sandbox]
AllowRemoteDatabase = true
```

也可以使用环境变量 `COSY_SANDBOX_ALLOW_REMOTE_DATABASE=true`（设置了环境变量前缀时要带上前缀），或者在测试代码中设置 `sandbox.Settings.AllowRemoteDatabase = true`。

## Sandbox 接口参考

### 新建实例
```go
func NewInstance(configPath, databaseType string) *Instance
```
databaseType 可选值：
  * mysql
  * pgsql
  * sqlite

### 注册模型
```go
func (instance *Instance) RegisterModels(models ...any) *Instance
```

### 运行测试用例
```go
func (instance *Instance) Run(f func(instance *Instance))
```

### 获取测试请求客户端
```go
func (instance *Instance) GetClient() *Client
```

## Client 接口参考
### 添加请求 Header
```go
func (c *Client) AddHeader(key, value string)
```

### 发送 GET 请求
```go
func (c *Client) Get(url string) (*Response, error)
```

### 发送 POST 请求
```go
func (c *Client) Post(url string, body any) (*Response, error)
```

### 发送 PUT 请求
```go
func (c *Client) Put(url string, body any) (*Response, error)
```

### 发送 DELETE 请求
```go
func (c *Client) Delete(url string) (*Response, error)
```

### 发送 PATCH 请求
```go
func (c *Client) Patch(url string, body any) (*Response, error)
```

### 发送 OPTIONS 请求
```go
func (c *Client) Options(url string) (*Response, error)
```

## 响应接口参考
```go
type Response struct {
	StatusCode int
	body       []byte
}
```

### 将响应体解码为 JSON
```go
func (r *Response) To(dest any) error
```

***
[1] 清理环境基于 Run 函数的 defer，如果出现 Fatal 等不可 recover 的错误，可能会导致清理环境失败。
