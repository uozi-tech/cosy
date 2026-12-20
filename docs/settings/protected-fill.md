# 保护性填充
保护性填充用于批量修改设置的值，targetSettings 为目标设置，newSettings 为新设置，均为结构体指针。

该函数通常用于将用户从前端传入的设置应用到程序中，为了确保安全性，如果目标设置结构体中字段的 Tag 中有 `protected:"true"`，则不会被修改。

```go
func ProtectedFill(targetSettings any, newSettings any) error
```

::: info 注意
无论使用 INI、TOML、YAML 还是 JSON 配置格式，`ProtectedFill` 函数的行为都是一致的。
:::

## 填充规则

自 v1.38.0 起：

- 按**字段名**填充，两个结构体的类型可以不同。此前按字段顺序填充，结构体不同时会把值填到别的字段，或者直接 panic。
- newSettings 中没有的字段保持不变，targetSettings 中没有的字段会被忽略。newSettings 中有而请求没有传的字段是零值，**会**覆盖原来的值。
- 嵌套的结构体和结构体指针会逐层处理，内层字段的 `protected:"true"` 同样有效。切片和 map 整体替换；如果其元素含有受保护的字段，则返回错误，因为无法判断新旧元素的对应关系。
- 同名字段的类型不同时返回错误，此时 targetSettings 不会有任何改动。函数此前没有返回值，请检查返回的错误。

## 内置的受保护字段

自 v1.38.0 起，内置配置中的密钥字段带有 `protected:"true"`，包括 `AppSettings.JwtSecret`、`DataBaseSettings.Password`、`RedisSettings.Password`、`SLSSettings.AccessKeySecret` 和 `LogIntakeSettings.Token`。

如果项目提供了修改这些字段的功能，需要在完成鉴权后直接赋值：

```go
if json.Database.Password != "" {
    settings.DataBaseSettings.Password = json.Database.Password
}
```

这些字段同时带有 `json:"-"`，不会从请求的 JSON 绑定到内置结构体，需要在请求结构体里另外声明。

## 示例

```go
package settings

import (
    "github.com/uozi-tech/cosy"
    "github.com/uozi-tech/cosy/settings"
    "github.com/gin-gonic/gin"
    "net/http"
)

func UpdateSettings(c *gin.Context) {
    var json struct {
        Server struct {
            Host string `json:"host" binding:"ip"`
            Port uint   `json:"port"`
        } `json:"server"`
    }
    if !cosy.BindAndValid(c, &json) {
        return
    }

    // 只会修改 Host 和 Port
    err := settings.ProtectedFill(settings.ServerSettings, &json.Server)
    if err != nil {
        cosy.ErrHandler(c, err)
        return
    }

    // 保存设置到配置文件 (支持 INI、TOML、YAML 和 JSON 四种格式)
    err = settings.Save()
    if err != nil {
        cosy.ErrHandler(c, err)
        return
    }

    c.JSON(http.StatusOK, settings.ServerSettings)
}
```

::: info 返回配置时不包含密钥
自 v1.38.0 起，内置配置中的密钥字段不会出现在 JSON 里，像示例那样直接返回配置结构体不会泄露密码和令牌。项目自己注册的配置需要为密钥字段加上 `json:"-"`，见[注册设置](./register#密钥字段)。
:::

::: tip
自 v1.38.0 起，`Save()` 会检查写入的内容能否原样读回，字符串里的引号、换行等不会再破坏配置文件，详见[热更新](./update#无法写入的值)。
:::
