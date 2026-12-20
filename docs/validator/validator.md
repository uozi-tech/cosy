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

## 按目标字段的类型校验

自 `v1.38.0` 起，比较大小和内容的规则校验的是**将要写入字段的值**，而不是客户端发来的 JSON 类型。涉及 `min`、`max`、`len`、`gt`、`gte`、`lt`、`lte`、`eq`、`ne`、`oneof` 和 `omitempty`，写在 `dive` 之后或用 `|` 组合时同样适用。

| 字段与规则 | 请求中的值 | 写入的值 | 结果 |
|---|---|---|---|
| `Age int`，`max=150` | `"18"` | `18` | 通过 |
| `Age int`，`max=150` | `"99999999"` | `99999999` | 不通过 |
| `Password string`，`min=8` | `8` | `"8"` | 不通过 |
| `Price decimal.Decimal`，`max=100` | `"1e9999"` | `1e9999` | 不通过 |
| `Status int`，`oneof=1 2` | `1` | `1` | 通过（此前 JSON 数字永远不通过） |

补充说明：

- 目标字段是字符串时，其余规则（`required` 除外）看到的也是转换后的字符串。
- `required` 仍然按请求中的值判断：整数字段收到 `"0"` 可以通过，字符串字段收到 `0` 不能通过。
- 以下情况沿用原来的行为，按请求中的值校验：模型里没有对应的字段、字段类型是 `any`、普通结构体或 `time.Time`，以及值无法转换成字段类型（随后解码会报错）。
- `json:"-"` 的字段如果写了 `cosy:"json:password"`，会按 `password` 找到它的类型。
- 字段类型通过 `map2struct.RegisterTypeDecoder` 注册了解码函数时，校验阶段也会调用一次该函数，它不应该有副作用。

::: warning 数值字段上的长度规则
`len`、`min`、`max` 用在数值字段上时比较的是数值，即使请求中的值是字符串。`Code int` 配 `len=6` 会拒绝 `"123456"`，因为 123456 不等于 6。需要限制位数时，请把字段定义为字符串，或改用数值范围，例如 `min=100000,max=999999`。
:::

### 跨字段规则不可用

`SetValidRules` 和 cosy 标签里的规则每次只校验一个字段，看不到其他字段，因此引用其他字段的规则不能按预期工作：

| 规则 | 实际效果 |
|---|---|
| `required_if`、`required_unless`、`required_with`、`required_without`、`excluded_if`、`excluded_with` 等 | 不判断条件：字段没有提交时一律不通过，提交了就通过 |
| `nefield` 等 | 字段没有提交时不通过，提交了就通过 |
| `eqfield`、`gtfield`、`ltfield`、`eqcsfield`、`fieldcontains` 等 | 一律不通过 |

需要比较多个字段时，请在 `BeforeDecodeHook` 或 `BeforeExecuteHook` 中判断，或使用 `BindAndValid`，它校验的是整个结构体。

## 嵌套对象的规则

规则可以按字段嵌套，值是对象或对象数组时都适用：

```go
c.SetValidRules(gin.H{
	"name": "required",
	"profile": gin.H{
		"nickname": "required,max=20",
		"bio":      "omitempty,max=200",
	},
	"contacts": gin.H{
		"phone": "required",
	},
})
```

自 `v1.38.0` 起：

- 嵌套规则可以写成 `gin.H`、`map[string]any` 或其他同构的 map。此前只认 `map[string]any`，写成 `gin.H` 的嵌套规则不会生效。
- 嵌套对象里没有写规则的字段会被丢弃，与顶层一致。此前只过滤顶层字段。
- 对象数组里的每个对象都会校验，此前传数组一定不通过。
- 没有提交的嵌套对象按空对象校验，只有其中含 `required` 之类的规则才会不通过。此前只要没有提交就不通过。
- `SetValidRules` 不再修改传入的 map，可以放心把规则定义成包级变量。

嵌套对象如果只写了一条普通规则（例如 `"profile": "omitempty"`），对象里的字段仍会全部写入。`json:"-"` 的字段除外，它们自 `v1.38.0` 起不能再用键名 `"-"` 写入。

## 类型转换与数值范围

校验通过的数据会按字段类型做宽松转换，例如 `"18"` 可以写入整数字段，`8` 可以写入字符串字段。自 `v1.38.0` 起，超出字段范围的数值会报错，不再被截断或回绕：

- `256` 写入 `uint8`、`128` 写入 `int8`、负数写入无符号整数都会报错；
- 毫秒时间戳对应的年份必须在 0–9999 之间；
- 字符串 `"NaN"`、`"Inf"`、`"-Inf"` 不能写入浮点字段；
- 小数写入整数字段时仍然舍去小数部分。

无法转换时，`Create`、`Modify` 和 `Custom` 响应 400，见[错误处理](../error-handler/index.md#请求数据无法写入模型)。

### 大整数

`ctx.Payload` 中的数字是 `float64`，它无法精确表示超过 2^53（9007199254740992）的整数。自 `v1.38.0` 起，绝对值超过 2^53 的 JSON 整数保留原值，在 `ctx.Payload` 中的类型如下：

| 整数 | 类型 |
|---|---|
| 绝对值不超过 2^53，以及所有小数和科学计数法 | `float64`（不变） |
| 超过 2^53，`int64` 放得下 | `int64` |
| `int64` 放不下，`uint64` 放得下 | `uint64` |
| 更大 | `json.Number` |

如果钩子里对这样的字段写了 `ctx.Payload["id"].(float64)`，收到大整数时断言会失败。建议改用 `cast.ToUint64(ctx.Payload["id"])`，或直接在解码之后读取 `ctx.Model`。`RegisterTypeDecoder` 注册的解码函数会收到上表中的类型，自定义校验规则会收到 `int64` 和 `uint64`。

JavaScript 的数字同样只精确到 2^53，浏览器端请继续用字符串传递大整数。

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

## 规则参数中的冒号

自 `v1.38.0` 起，cosy 标签只按第一个冒号拆分，规则参数里可以包含冒号，例如 `cosy:"add:required,datetime=15:04"`、`cosy:"all:startswith=https://"`。此前从参数里的冒号开始，后面的内容（包括其后的规则）会被丢弃，请检查升级后重新生效的规则是否符合预期。

## 扩展

我们扩展了 https://github.com/go-playground/validator 验证器的方法

如果你已经使用了项目级简化方案，可以直接使用下列规则。

### 日期
验证一个字符串是否满足 `YYYY-MM-DD`

规则：`date`

### 安全字符串
验证一个字符串是否满足 `a-zA-Z0-9-_./: ` 以及中文字符串 `\p{L}\p{N}-_.—— `。

规则：`safety_text`
