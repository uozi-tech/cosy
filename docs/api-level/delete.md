# 删除

::: warning 提示
路由规则中应包含 `:id` 参数，如 `/user/:id`。
:::

一般情况下，使用下面的方法即可软删除记录：

```go
func DestroyUser(c *gin.Context) {
    cosy.Core[model.User](c).Destroy()
}
```

## 彻底删除

自 `v1.38.0` 起，`permanent=true` 参数默认不生效。需要让客户端通过该参数彻底删除记录（包括已经在回收站中的记录）时，请显式开启：

```go
func DestroyUser(c *gin.Context) {
    cosy.Core[model.User](c).AllowPermanentDelete().Destroy()
}
```

使用 `Api` 注册路由时，在 `InitRouter` 之前开启：

```go
cosy.Api[model.User]("users").AllowPermanentDelete().InitRouter(g)
```

::: warning 注意
没有开启时 `permanent` 参数会被忽略：正常的记录只会被软删除，已经在回收站中的记录返回 404。升级前有回收站功能的项目需要加上这一行，并通过中间件或在调用前判断，限制谁可以彻底删除。

`AllowPermanentDelete()` 必须在 `Destroy()` 之前调用，在钩子中调用不会生效。
:::

如果默认情况下就想彻底删除记录，请使用下面的方法，它不需要开启上面的选项：

```go
func DestroyUser(c *gin.Context) {
    cosy.Core[model.User](c).PermanentlyDelete()
}
```

如果执行成功，将会响应 StatusCode = 204，body 为空。

## ID 格式

自 `v1.38.0` 起，路径中格式不正确的 ID 返回 400（之前返回 404，或被当作另一个 ID 处理，例如 `/user/0x1`、`/user/01` 会被当作 1）：

- 默认构建和 `sonyflake_str` 构建：只接受十进制整数，不能有前导零、符号或小数点。
- `uuid` 和 `cuid2` 构建：只接受字母、数字和 `-`、`_`、`.`、`:`、`@`，所以自行指定的 ID（例如云资源的实例 ID）仍然可用。

`ctx.GetParamID()` 使用相同的规则，格式不正确时返回零值。

## 生命周期

1. 查询原记录
2. **Prepare** (Hook)
3. 检查记录是否在 **GormScope** 范围内
4. **BeforeExecute** (Hook)
5. 应用 **GormScope** 并执行删除操作
6. **Executed** (Hook)

```mermaid
flowchart TD
  A[请求到达] --> P[Prepare: 解析 ID 与 是否永久删除]
  P --> PERM{永久删除?}
  PERM -- 是 --> US[Unscoped 模式]
  PERM -- 否 --> KEEP[软删除]
  US --> LOAD[加载原记录]
  KEEP --> LOAD
  LOAD --> LERR{加载成功?}
  LERR -- 否 --> E404[记录不存在 返回 404] --> END
  LERR -- 是 --> PRE[prepareHook 执行]
  PRE --> SCOPE{记录在 GormScope 范围内?}
  SCOPE -- 否 --> E404
  SCOPE -- 是 --> BE[BeforeExecute Hook]
  BE --> DEL[应用 GormScope 并执行删除]
  DEL --> DERR{删除出错?}
  DERR -- 是 --> E500[AbortWithError 错误响应] --> END
  DERR -- 否 --> EX[Executed Hook]
  EX --> COMMIT{使用事务?}
  COMMIT -- 是 --> COM[提交事务]
  COMMIT -- 否 --> RESP
  COM --> RESP[返回 204 No Content]
```

在这个功能中，我们提供了三个钩子，分别是 `BeforeExecuteHook`，`GormScope` 和 `ExecutedHook`。

你可以在 `BeforeExecuteHook` 中设置删除条件，

也可以在 `GormScope` 中限制 SQL 查询条件来阻止越权的删除操作（可以直接注册，也可以在钩子中注册）。自 `v1.38.0` 起，范围外的记录返回 404，与不存在的记录一致（之前返回 204），并且不会执行 `BeforeExecuteHook` 和 `ExecutedHook`；只有当 `GormScope` 是在 `BeforeExecuteHook` 中注册时，`BeforeExecuteHook` 才会先执行。

在 `ExecutedHook` 中，`ctx.OriginModel` 是原记录，可以执行其他操作，比如发送邮件，记录日志等。

::: warning 注意
`v1.38.0` 之前，删除（以及批量删除、恢复、批量恢复）虽然可以注册 `ExecutedHook`，但它不会被调用。自 `v1.38.0` 起，`ExecutedHook` 在删除操作之后、提交事务之前执行，与创建、修改一致：使用 `WithTransaction()` 时，在 `ExecutedHook` 中调用 `ctx.AbortWithError` 会回滚这次删除。自 `v1.38.0` 起，提交事务失败时接口会返回错误，而不是成功。
:::

## 表名称

使用 `SetTable(table string, args ...any)` 时，查询原记录和删除都在指定的表上进行。`v1.38.0` 之前，这种写法在记录存在时会 panic。
