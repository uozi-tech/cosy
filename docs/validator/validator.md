# 验证器

## 说明
客户端提交 JSON Payload，经过 Validator 验证并过滤暂存在 `ctx.Payload` 中，他是一个 `gin.H` 类型。

如果验证不通过，API 将会直接响应 StatusCode = 406，并返回错误原因，这通常方便进行错误表单的处理。

```json
{
    "scope": "validate",
    "code":  406,
    "errors": {
        "name": "required",
        "uid":  "db_unique",
        "check_at": "date",
        "status": "required,min=0,max=2"
    },
    "message": "Requested with wrong parameters"
}
```

## 默认修剪首尾空白与不可见字符

CRUD 管线（创建、修改、批量修改、`Custom`）和 `BindAndValid` 在 JSON 解码之后、执行校验规则之前，会对入参里的每个字符串做首尾修剪，然后才入库。修剪发生在校验之前，所以：

- `required` 会拒绝只有空格或不可见字符的值；
- `max` / `min` 按修剪后的长度计算；
- `db_unique` 用修剪后的值查重，`"A "` 不会绕过已有的 `"A"`。

只修剪首尾，字符串中间的内容保持不变。会被去掉的字符：

- Unicode 空白：空格、`\t` `\n` `\v` `\f` `\r`、NBSP `U+00A0`、全角空格 `U+3000` 等（`unicode.IsSpace`）；
- 不可见格式字符：BOM `U+FEFF`、零宽空格 `U+200B`、`U+200C`、`U+200D`、`U+2060`、软连字符 `U+00AD`、`U+180E`。

双向文本控制符（如 `U+200F`）和 tag 字符（旗帜 emoji 的结尾）即使在首尾也会保留。

范围：

- CRUD 管线只修剪 rules 中出现的字段，嵌套对象、数组里的字符串一并处理；
- `BindAndValid` 修剪目标中所有导出的字符串字段，包括指针、切片、map 和 `any` 里的字符串；`json:"-"` 字段和未导出字段不动，`[]byte` 不当作文本处理。

### 跳过修剪：`notrim`

密码、代码片段、缩进敏感的配置等需要原样保存的字段，加上 `notrim` 规则即可跳过修剪。`notrim` 本身不做任何校验，可以和其他规则组合：

```go
type User struct {
	model.Model
	Name     string `json:"name" cosy:"add:required;update:omitempty"`
	Password string `json:"-" cosy:"json:password;add:required,notrim;update:omitempty,notrim"`
}
```

```go
// 手动设置规则
c.SetValidRules(gin.H{"password": "required,notrim"})

// BindAndValid 的结构体
type LoginForm struct {
	Password string `json:"password" binding:"required,notrim"`
}
```

如需整体关闭，将 `settings.ServerSettings.DisablePayloadTrim` 设置为 `true`。

::: warning 升级注意
修剪默认开启。已有用户的密码如果首尾带空格，而登录接口没有加 `notrim`，修剪后的密码将与存量哈希不一致。请给密码类字段在注册、修改和登录三处统一加上 `notrim`。
:::

### 在其他入口复用

Excel 导入、消息队列、查询条件等不经过 cosy 入参管线的数据，可以用同一个函数修剪，保证写入和匹配两端一致：

```go
import "github.com/uozi-tech/cosy/valid"

no := valid.TrimText(cell) // "000013907978\uFEFF" -> "000013907978"
```

## 扩展

我们扩展了 https://github.com/go-playground/validator 验证器的方法

如果你已经使用了项目级简化方案，可以直接使用下列规则。

### 日期
验证一个字符串是否满足 `YYYY-MM-DD`

规则：`date`

### 安全字符串
验证一个字符串是否满足 `a-zA-Z0-9-_./: ` 以及中文字符串 `\p{L}\p{N}-_.—— `。

规则：`safety_text`
