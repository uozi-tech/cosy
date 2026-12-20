# 错误处理


## 基本使用
在 `v1.10.0` 中，我们引入了新的错误类型 `cosy.Error` 并且实现了 `go error` 的接口。
```go
type Error struct {
	Code    int32  `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	return e.Message
}
```

你可以在任何地方使用 NewError 来创建一个 `cosy.Error` 对象。

```go
func NewError(code int32, message string) *Error
```

我们建议将错误信息集中管理，例如：

```go
package user

import (
	"github.com/uozi-tech/cosy"
)

var (
	ErrMaxAttempts           = cosy.NewError(4291, "Too many requests")
	ErrPasswordIncorrect     = cosy.NewError(4031, "Password incorrect")
	ErrUserBanned            = cosy.NewError(4033, "User banned")
	ErrUserWaitForValidation = cosy.NewError(4032, "The user is waiting for validation")
)
```

接下来，您只需要在业务层调用 `cosy.ErrHandler(c, err)`

```go
func ErrorHandler(c *gin.Context, err error)
```

在 `cosy.ErrHandler` 中，我们会做如下逻辑处理：

1. 如果错误是一个 `gorm.ErrRecordNotFound`，则返回
```json
{
  "code": 404,
  "message": "record not found"
}
```

2. 如果错误是一个 `cosy.Error`，则会返回
```
{
  "code": 错误码,
  "message": 错误信息
}
```

3. 其他情况（通常情况是未知错误、或者是由于设计缺陷引起）

在 `ServerSettings.RunMode` 为 `debug`、`test` 的情况下，函数会输出：
```json
{
  "message": "未知的错误信息"
}
```

在 `ServerSettings.RunMode` 为 `release` 的情况下，函数会统一输出，如需查看实际错误，请检查控制台日志。
```json
{
  "message": "Server error"
}
```

## 作用域
为了方便对错误码进行管理，我们建议使用作用域对错误码进行管理。

在 `v1.11.0` 中，我们新增了一个 `cosy.NewErrorScope` 函数，用于创建一个错误码作用域。

```go
func NewErrorScope(scope string) *ErrorScope
```

接下来，您可以使用 `ErrorScope` 的 `New` 方法来创建一个错误。

```go
func (s *ErrorScope) New(code int32, message string) error
```

例如：

```go
package user

import "github.com/uozi-tech/cosy"

var (
	e                             = cosy.NewErrorScope("user")
	ErrMaxAttempts                = e.New(4291, "Too many requests")
	ErrPasswordIncorrect          = e.New(4031, "Password incorrect")
	ErrUserBanned                 = e.New(4033, "User banned")
)
```

当 `cosy.ErrHandler` 处理由 `cosy.ErrorScope` 创建的错误时，将会响应以下结构的 JSON:

```
{
  "scope": 作用域,
  "code": 错误码,
  "message": 错误信息,
}
```

届时，前端可以根据获取到的 `scope` 和 `code` 来进行相应的处理。

## 附加参数
在 `v1.12.0` 中，我们新增了一个 `cosy.NewErrorWithParams` 方法，用于在创建错误时附加额外的参数。

```go
func NewErrorWithParams(code int32, message string, params ...string) error
```

需要注意的是，message 的内容需要包含 `{index}` 作为参数的占位符，否则在控制台的打印中不能输出正确的错误信息，例如：

```go
e = cosy.NewErrorScope("tracking")

cErr := e.NewWithParams(500, "跟踪信息 {0} 的错误是 {1}", "foo", "bar")
```

当使用 `logger` 打印时候，它将会输出：
```
跟踪信息 foo 的错误是 bar
```

使用 `cosy.Errhander` 处理时，会响应：
```json
{
  "scope": "tracking",
  "code": 500,
  "message": "跟踪信息 {0} 的错误是 {1}",
  "params": ["foo", "bar"]
}
```

您也可以直接使用 `cosy.NewErrorWithParams` 来创建一个无作用域的错误，在使用 `cosy.ErrHandler` 处理时，会响应：
```json
{
  "code": 500,
  "message": "跟踪信息 {0} 的错误是 {1}",
  "params": ["foo", "bar"]
}
```

## 为现有错误附加参数

在 `v1.17.0` 中，我们新增了 `cosy.WrapErrorWithParams` 函数，用于为现有的 `cosy.Error` 类型错误附加额外的参数。

```go
func WrapErrorWithParams(err error, params ...string) error
```

这个函数可以在处理错误的过程中，根据上下文动态地为错误添加参数，例如：

```go
// 创建一个基础错误
baseErr := cosy.NewError(500, "处理时发生错误 {0}")

// 在某处处理时，为错误附加参数
func processItem() error {
    // 一些操作...
    if err != nil {
        return cosy.WrapErrorWithParams(baseErr, err.Error())
    }
    return nil
}
```

如果传入的不是 `cosy.Error` 类型的错误，函数会原样返回错误而不做任何修改。

## 请求数据无法写入模型

`Create`、`Modify` 和 `Custom` 在校验通过之后把请求数据写入模型。数据与字段类型不符（例如向整数字段提交 `"abc"`）或数值超出字段范围时，自 `v1.38.0` 起响应 400，`debug` 和 `release` 模式相同：

```json
{
  "code": 400,
  "message": "1 error(s) decoding:\n\n* cannot parse 'age' as int: invalid syntax"
}
```

此前响应 500，在 `release` 模式下 `message` 为 `Server Error`。响应体的结构没有变化。

每条错误以 `* ` 开头，格式如下，一次最多列出 20 条：

| 格式 | 含义 |
|---|---|
| `cannot parse '字段' as int: 原因`（或 `uint`、`float`、`bool`） | 无法转换，或超出范围（`value out of range`） |
| `'字段' expected type '类型', got unconvertible type '类型'` | JSON 类型不符 |
| `'字段' expected a map, got '类型'` | 需要对象 |
| `error decoding '字段': 原因` | 时间、日期、`decimal` 等类型无法解析 |

自 `v1.38.0` 起，错误文本不再包含提交的值和 map 的键名（显示为 `labels[*]`），它会写入日志和响应，而提交的内容可能是密码。直接调用 `map2struct.WeakDecode` 得到的错误文本也是如此，其状态码由调用方决定。

## 声明 HTTP 状态码

在 `v1.38.0` 中，我们新增了 `cosy.WithHTTPStatus` 函数，用于声明某个错误由 `cosy.ErrHandler`（以及 `ctx.AbortWithError`）响应时使用的 HTTP 状态码。

```go
func WithHTTPStatus(err error, status int) error
```

此前所有 `cosy.Error` 都以 HTTP 500 响应；不声明时仍然是 500，现有代码的行为不变。推荐在定义错误的地方一并声明：

```go
package article

import (
	"net/http"

	"github.com/uozi-tech/cosy"
)

var (
	e                  = cosy.NewErrorScope("article")
	ErrArticleNotFound = cosy.WithHTTPStatus(e.New(4041, "Article not found"), http.StatusNotFound)
	ErrSlugConflict    = cosy.WithHTTPStatus(e.New(4091, "Slug already exists"), http.StatusConflict)
)
```

说明：

- 响应体不变，仍然是 `scope`、`code`、`message`、`params`，状态码不会出现在 JSON 里（`Error.HTTPStatus` 的 JSON 标签是 `-`）。
- `WithHTTPStatus` 返回一个新的错误副本，不修改传入的错误；传入的不是 `cosy.Error` 时原样返回。
- 只接受 400–599，其他值在响应时被忽略，仍然返回 500。
- 经 `fmt.Errorf("...: %w", err)` 包装后状态码依然生效；`cosy.WrapErrorWithParams` 会保留状态码（同时不再与原错误共享 `Params` 的底层数组）。
- 动态创建的错误（例如 `e.NewWithParams(...)`）在返回处包一层 `cosy.WithHTTPStatus` 即可。
- 文档生成器（`errdef`）按 `e.New(code, "message")` 匹配，写成上例的一行形式不影响生成。
- 把已有错误从 500 改成 4xx 时，请先确认前端对 401 / 403 / 404 等状态的全局处理（例如 401 跳转登录）不会误伤业务错误。

