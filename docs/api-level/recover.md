# 恢复（对于软删除）

::: warning 提示
路由规则中应包含 `:id` 参数，如 `/user/:id`。
:::

```go
func DestroyUser(c *gin.Context) {
    cosy.Core[model.User](c).Recover()
}
```

## 生命周期

1. 应用已注册的 **GormScope** 并查询已删除的记录
2. **Prepare** (Hook)
3. 检查记录是否在钩子注册的 **GormScope** 范围内
4. **BeforeExecute** (Hook)
5. 应用 **GormScope** 并执行恢复操作
6. **Executed** (Hook)

```mermaid
flowchart TD
  A[请求到达] --> P[Prepare: 解析 ID 与 Unscoped 与 应用 GormScope]
  P --> LOAD[加载已删除记录]
  LOAD --> LERR{加载成功?}
  LERR -- 否 --> E404[记录不存在 返回 404] --> END
  LERR -- 是 --> PRE[prepareHook 执行]
  PRE --> SCOPE{记录在 GormScope 范围内?}
  SCOPE -- 否 --> E404
  SCOPE -- 是 --> BE[BeforeExecute Hook]
  BE --> REC[根据模型配置设置 deleted_at 为 nil 或 0]
  REC --> RERR{恢复出错?}
  RERR -- 是 --> E500[AbortWithError 错误响应] --> END
  RERR -- 否 --> EX[Executed Hook]
  EX --> COMMIT{使用事务?}
  COMMIT -- 是 --> COM[提交事务]
  COMMIT -- 否 --> RESP
  COM --> RESP[返回 204 No Content]
```

如果执行成功，将会响应 StatusCode = 204，body 为空。

在这个功能中，我们提供了三个钩子，分别是 `BeforeExecuteHook`，`GormScope` 和 `ExecutedHook`。

你可以在 `BeforeExecuteHook` 中设置恢复的条件

也可以在 `GormScope` 中限制 SQL 查询条件来阻止越权的恢复操作，范围外的记录返回 404

在 `ExecutedHook` 中，`ctx.Model` 是恢复的记录，你可以执行其他操作，比如发送邮件，记录日志等。

::: warning 注意
`v1.38.0` 之前恢复操作不会调用 `ExecutedHook`。自 `v1.38.0` 起它在恢复之后、提交事务之前执行；使用 `WithTransaction()` 时在其中调用 `ctx.AbortWithError` 会回滚这次恢复。自 `v1.38.0` 起，提交事务失败时接口会返回错误，而不是成功。
:::

::: danger 升级前请核对
`v1.38.0` 之前，在钩子（例如 `RecoverHook`、`PrepareHook`、`BeforeExecuteHook`）中注册的 `GormScope` 对恢复操作不生效，可以恢复范围外的记录。自 `v1.38.0` 起它们会生效。如果钩子中的 `GormScope` 排除了已删除的记录，或者使用了恢复时不满足的条件，恢复会返回 404，请调整这些条件。
:::

自 `v1.38.0` 起，路径中格式不正确的 ID 返回 400，规则见[删除](./delete.md#id-格式)。使用 `SetTable` 时，恢复操作写入指定的表（之前只有查询使用该表，写入的是模型的表）。
