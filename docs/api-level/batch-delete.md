# 批量删除

::: warning 提示
当前方法不提供项目级简化。
:::

一般情况下，使用下面的方法即可软删除记录：
```go
type batchDeleteStruct[T] struct {
   IDs     []string `json:"ids"`
}

func BatchDestroy(c *gin.Context) {
    core := cosy.Core[model.User](c).BatchDestroy()
}
```
自 `v1.38.0` 起，`permanent=true` 参数默认不生效（会被忽略，只进行软删除）。需要让客户端通过该参数彻底删除记录时，请显式开启：

```go
func BatchDestroy(c *gin.Context) {
    cosy.Core[model.User](c).AllowPermanentDelete().BatchDestroy()
}
```

如果默认情况下就想彻底删除记录，请使用下面的方法，它不需要开启上面的选项：

```go
func BatchDestroy(c *gin.Context) {
    cosy.Core[model.User](c).PermanentlyBatchDelete()
}
```

如果执行成功，将会响应 StatusCode = 204，body 为空。

## 生命周期

1. **BeforeExecute** (Hook)
2. **GormScope** (Hook)
3. 执行删除操作
4. **Executed** (Hook)

```mermaid
flowchart TD
  A[请求到达] --> P[Prepare 验证请求 ids]
  P --> OK{绑定成功且 IDs 非空?}
  OK -- 否 --> NO204[204 No Content]
  NO204 --> END
  OK -- 是 --> PERM{永久删除?}
  PERM -- 是 --> US[Unscoped 模式]
  PERM -- 否 --> KEEP[软删除]
  US --> BE[BeforeExecute Hook]
  KEEP --> BE
  BE --> DEL[应用 GormScope 并按 IDs 删除]
  DEL --> DERR{删除出错?}
  DERR -- 是 --> E500[AbortWithError 错误响应]
  E500 --> END
  DERR -- 否 --> EX[Executed Hook]
  EX --> RESP[204 No Content]
```

在这个功能中，我们提供了三个钩子，分别是 `BeforeExecuteHook`，`GormScope` 和 `ExecutedHook`。

你可以在 `BeforeExecuteHook` 中设置删除条件，

也可以在 `GormScope` 中限制 SQL 查询条件来阻止越权的删除操作。

使用 `WithTransaction()` 时，在 `ExecutedHook` 中调用 `ctx.AbortWithError` 会回滚这次删除。自 `v1.38.0` 起，提交事务失败时接口会返回错误，而不是成功。

## BatchEffectedIDs
前端传递的 ID 列表，可以在 BeforeExecuteHook 和 ExecutedHook 中使用。

```go
ctx.BatchEffectedIDs []string
```

自 `v1.38.0` 起，在默认构建和 `sonyflake_str` 构建中，`ids` 的每一项都必须是十进制整数（不能有前导零、符号或小数点），否则返回 406，`errors.ids` 为 `invalid`。之前 `0x1`、`01` 会被当作 1，非法值会被当作 0。该规则同样适用于批量更新和批量恢复。

钩子可以从 `ctx.BatchEffectedIDs` 中移除不允许操作的 ID，全部移除后不会删除任何记录。
