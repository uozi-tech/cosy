# 单个记录

在 Gin Handler Func 中，使用 `cosy.Core[类型](c)` 初始化一个 Core 对象

```go
func GetUser(c *gin.Context) {
    cosy.Core[model.User](c).Get()
}
```

上面的代码中，`c` 是来自 Gin Handler Func 的 `*Context`，`model.User` 是我们定义的一个 Gorm 模型。

::: warning 提示
路由规则中应包含 `:id` 参数，如 `/user/:id`。
:::

在 Controller 中只需要一行代码，即可实现获取单个记录的接口。

## 预加载
使用链式方法来设置查询条件，例如可以 Preload 这个用户的用户组
```go
func GetUser(c *gin.Context) {
    cosy.Core[model.User](c).SetPreloads("User").Get()
}
```

## 表名称
使用 `SetTable(table string)` 方法来设置表名，通常用于 SQL View 查询。
```go
func GetUser(c *gin.Context) {
    cosy.Core[model.User](c).SetTable("user_view").Preload("User").Get()
}
```

## GormScope
Cosy 提供了 `GormScope(fx func(tx *gorm.DB) *gorm.DB)` 方法，可以在执行数据库查询时调用 Gorm 的方法。

```go
func GetUser(c *gin.Context) {
   cosy.Core[model.User](c).
   SetTable("user_view").
   GormScope(func(tx *gorm.DB) *gorm.DB {
        return tx.Where("status", 1)
   }).
   Preload("Group").
   Get()
}
```

## Transformer
Cosy 提供了 `SetTransformer[K any](fx func(user *model.User) K)` 方法，可以在返回响应之前对数据进行处理。返回类型 `K` 会根据传入的函数自动推断。

```go
type APIUser struct {
   model.User
   GroupName string `json:"group_name"`
}

func GetUser(c *gin.Context) {
   cosy.Core[model.User](c).
      SetTransformer(func(user *model.User) *APIUser {
         var group string
         if user.Group != nil {
            group = user.Group.Name
         }
         return &APIUser{
            User:      *user,
            GroupName: group,
         }
      }).
      Preload("Group").
      Get()
}
```

## Scan
使用 SQL View 后或者其他情况需要扩展原有模型的字段，可以使用 `SetScan[K any](fx func(tx *gorm.DB) K)` 方法，自定义扫描函数。返回类型 `K` 会根据传入的函数自动推断。
通过 tx 指针可以执行更加复杂的 SQL 操作，如 JOIN、Where 等。

```go
type UserView struct {
   model.User
   GroupName string `json:"group_name"`
}

func GetUser(c *gin.Context) {
   cosy.Core[model.User](c).
   SetScan(func(tx *gorm.DB) []UserView {
      users := make([]UserView, 0)
      tx.Scan(&users)
      return users
   }).
   SetTable("user_view").
   Preload("Group").
   Get()
}
```

自 `v1.38.0` 起，传给扫描函数的 `tx` 已经带有 `id = ?` 条件，并排除已软删除的记录，所以上面的例子最多返回一条记录。之前 `:id` 会被忽略，需要在函数中自行添加条件，否则会返回整张表。需要注意：

- 使用的表或视图必须包含 `id` 列，模型有 `DeletedAt` 字段时还必须包含 `deleted_at` 列。
- 需要读取已软删除的记录时，在扫描函数中使用 `tx.Unscoped()`。
- 路由没有 `:id` 参数，且没有在钩子中设置 `ctx.ID` 时，不添加这些条件。

::: warning 注意
`setScan` 不能和 `setTransformer` 一起使用，若同时使用，将只执行 `setScan` 函数。
:::

## 自定义响应构建
获取单条记录时，也可以使用 `SetResponseBuilder` 自定义最终输出。

```go
func GetUser(c *gin.Context) {
   cosy.Core[model.User](c).
      SetResponseBuilder(func(ctx *cosy.Ctx[model.User]) {
         // 对单条查询结果做后处理
         result := ctx.ResultData
         ctx.JSON(http.StatusOK, result)
      }).
      Get()
}
```

::: tip 提示
在查询流程中，`ExecutedHook` 与 `SetResponseBuilder` 都可以读取 `ctx.ResultData`。若需要原始默认响应，可使用 `ctx.GetDefaultResponseData()`。
:::

## 生命周期

1. **BeforeExecute**
2. 执行获取操作
3. **Executed**
4. 返回响应

自 `v1.38.0` 起，路径中格式不正确的 ID 返回 400，规则见[删除](./delete.md#id-格式)；使用 `WithTransaction()` 时，提交事务失败会返回错误，而不是成功。

```mermaid
flowchart TD
  A[请求到达] --> P[Prepare: 解析 ID 与 getHook 与 prepareHook]
  P --> BE[BeforeExecute Hook]
  BE --> DB[应用 GormScope 与 可选表 与 预加载与联结]
  DB --> SCAN{是否配置 Scan?}
  SCAN -- 是 --> R[添加 ID 条件并调用 scan]
  R --> RERR{返回错误?}
  RERR -- 是 --> E[AbortWithError 错误响应] --> END
  RERR -- 否 --> RDATA1[写入 ctx.ResultData]
  SCAN -- 否 --> FIRST[按 ID 查询记录]
  FIRST --> FERR{查询出错?}
  FERR -- 是 --> E2[AbortWithError 错误响应] --> END
  FERR -- 否 --> RDATA2[写入 ctx.ResultData]
  RDATA1 --> EX[Executed Hook]
  RDATA2 --> EX
  EX --> RESP{是否配置 ResponseBuilder?}
  RESP -- 是 --> CUST[执行自定义响应]
  RESP -- 否 --> OK200[200 OK 返回 ctx.ResultData]
```

## 响应示例

::: tip 提示
`group` 使用的是指针，且 Json Tag 中加入 `omitempty` 参数，在返回响应时，如果它是空指针，就不会该字段。
:::

```json
{
  "id": 1,
  "name": "Jacky",
  "email": "me@jackyu.cn",
  "phone": "123456789",
  "avatar": "avatar.jpg",
  "last_active": "2024-01-01T00:00:00Z",
  "power": 1,
  "status": 1,
  "group_id": 1,
  "group": {
    "id": 1,
    "name": "Admin"
  },
  "group_name": "Admin"
}
```
