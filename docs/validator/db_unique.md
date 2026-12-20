# 数据库 Unique

这是一个用于检查对应字段在数据表中是否唯一的泛型函数。

```go
func DbUnique[T any](ctx context.Context, payload gin.H, columns []string, columnMapping map[string]string) (conflicts []string, err error)
```

通常情况下该函数并不需要被手动调用，我们提供了四种方案：

1. 在 cosy.Core 中调用 `SetUnique(columns ...string)` 方法。
2. 在项目级简化中，在模型定义时，为字段的 gorm tag 配置 `uniqueIndex`。

```go
type UserGroup struct {
	Model
	Name        string             `json:"name" cosy:"add:required;update:omitempty;list:fussy" gorm:"uniqueIndex"`
}
```

3. 在项目级简化中，在模型定义时，为字段的 cosy Tag 配置 `db_unique`。

```go
type UserGroup struct {
	Model
	Name        string             `json:"name" cosy:"add:required;update:omitempty;list:fussy;db_unique"`
}
```

4. 在 `SetValidRules` 的规则里写 `db_unique`，例如 `gin.H{"name": "required,db_unique"}`。自 `v1.38.0` 起可用，此前这样写的字段永远校验失败。

当验证不通过时，在错误信息 map 中该字段的错误标识为 `db_unique`。

## 校验方式

自 `v1.38.0` 起：

- 每个字段单独查询，并排除正在修改的记录本身。此前多个字段合并成一次查询，命中的第一行如果是记录本身就会放行。
- 请求中没有提交、或值为 `null` 的字段不参与校验，不再被误报为冲突。
- 比较的是将要写入的值，例如字符串字段收到数字 `123` 时按 `"123"` 查重。
- 已软删除的记录仍然算作占用。

### 多列唯一索引

多个字段共用一个 `uniqueIndex` 名称时，`Create` 和 `Modify` 会把它们作为一组校验：

```go
type Customer struct {
	model.Model
	SchemeID string `json:"scheme_id" cosy:"add:required;update:omitempty" gorm:"uniqueIndex:idx_scheme_name"`
	Name     string `json:"name" cosy:"add:required;update:omitempty" gorm:"uniqueIndex:idx_scheme_name"`
}
```

- 只有整组值都与另一条记录相同才算冲突，本次提交的字段都会标记为 `db_unique`。此前每一列都被当成单列唯一，同一个 `scheme_id` 下无法创建第二条记录。
- 修改时没有提交的列取记录的当前值；创建时如果没有提交全部列（例如某一列由钩子填写），则交给数据库判断。
- 如果某一列本身也需要唯一，请给它加上 `db_unique`。

带 `where` 条件的唯一索引（例如 `uniqueIndex:idx_slug,where:deleted_at IS NULL`）只约束部分记录，不再提前查重，由数据库判断。

### 以数据库为准

查重发生在写入之前，无法排除两个请求同时写入相同的值，因此请务必在数据库中建立唯一索引。自 `v1.38.0` 起，`Create` 和 `Modify` 写入时如果违反了唯一索引，且索引包含本次提交的字段，响应与查重失败相同（406，对应字段为 `db_unique`），不再是 500。

这依赖索引名与 GORM 标签一致。索引名对不上时仍然响应 500。

## CamelCase 字段映射

当模型使用 `json:"camelCase"` 和 `gorm:"column:snake_case"` 时，Cosy 会在内部自动建立列名映射，`db_unique`、`SetUnique()` 以及基于 `gorm:"uniqueIndex"` 的校验都会自动使用数据库真实列名。

```go
type User struct {
    Model
    DisplayName string `json:"displayName" cosy:"add:required;db_unique" gorm:"column:display_name;uniqueIndex"`
    Email       string `json:"emailAddress" cosy:"add:required;db_unique" gorm:"column:email_address;uniqueIndex"`
}
```

此时请求体可以直接使用：

```json
{
  "displayName": "jacky",
  "emailAddress": "me@example.com"
}
```

Cosy 会自动按 `display_name` 和 `email_address` 执行唯一性查询，并在冲突时仍返回 JSON 字段名：

```json
{
  "errors": {
    "displayName": "db_unique",
    "emailAddress": "db_unique"
  }
}
```
