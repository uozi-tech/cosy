# 注册设置

```go
func Register(name string, ptr any)
```

- `name`：分区名称
- `ptr`：结构体指针

::: info 注意
无论使用 INI、TOML、YAML 还是 JSON 配置格式，注册设置的方法都是相同的。区别仅在于配置文件的格式和内部实现。
:::

## 示例
注册一个 Minio 的设置

```go
package settings

import "github.com/uozi-tech/cosy/settings"

type Minio struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string `json:"-" protected:"true"`
	BucketName      string
	Secure          bool
}

var MinioSettings = &Minio{}

func init() {
	settings.Register("minio", MinioSettings)
}
```

## 密钥字段

密码、密钥、令牌这类字段建议加上两个 Tag：

- `json:"-"`：通过接口返回配置时（例如 `c.JSON(http.StatusOK, settings.MinioSettings)`）不输出该字段。使用 JSON 配置格式时，该字段仍会以字段名（如 `AccessKeySecret`）从配置文件读取和写入。
- `protected:"true"`：[保护性填充](./protected-fill)不会修改该字段。

两个 Tag 要一起使用：只有 `json:"-"` 时，从请求绑定的新设置里该字段总是空的，保护性填充会用空值覆盖原来的密钥。

内置配置里的密钥字段自 v1.38.0 起都带有这两个 Tag。

::: warning 注意
JSON 配置格式只处理配置结构体自身的字段。嵌套在内层结构体中的 `json:"-"` 字段不会被读取和写入，请把密钥放在最外层。
:::

## 配置文件示例

根据您使用的配置格式，可以用以下方式在配置文件中定义设置：

### INI 格式 (默认)

```ini
[minio]
Endpoint = play.min.io
AccessKeyID = minioadmin
AccessKeySecret = minioadmin
BucketName = mybucket
Secure = true
```

### TOML 格式 (使用 toml_settings 构建标签)

```toml
[minio]
Endpoint = "play.min.io"
AccessKeyID = "minioadmin"
AccessKeySecret = "minioadmin"
BucketName = "mybucket"
Secure = true
```

### YAML 格式 (使用 yaml_settings 构建标签)

```yaml
minio:
  endpoint: "play.min.io"
  accesskeyid: "minioadmin"
  accesskeysecret: "minioadmin"
  bucketname: "mybucket"
  secure: true
```

### JSON 格式 (使用 json_settings 构建标签)

```json
{
  "minio": {
    "Endpoint": "play.min.io",
    "AccessKeyID": "minioadmin",
    "AccessKeySecret": "minioadmin",
    "BucketName": "mybucket",
    "Secure": true
  }
}
```

::: warning 自定义 YAML 类型
从 v1.37 之后的版本起，Cosy 改用 `go.yaml.in/yaml/v4` 解析 YAML，原来的 `gopkg.in/yaml.v3` 已停止维护。如果注册的配置结构体里用到了 `yaml.Node`，或实现了 `UnmarshalYAML(*yaml.Node)`、返回 `*yaml.Node` 的 `MarshalYAML()`，请把 import 一并改为 `go.yaml.in/yaml/v4`。否则代码仍能编译，但读取配置时会报错，`MarshalYAML()` 则会把节点的内部字段写进配置文件。

已有的配置文件不用改，`Save()` 写出的缩进、引号和键的顺序也不变。差别有这些：

- 整数字段不再接受带小数的值。例如 `port: 80.5` 以前会截断成 `80`，现在会报错；`80.0` 仍然可以。
- 少数多行字符串的写法会变，例如以空行或制表符开头、行尾带空格的字符串，读回来的内容不变。
- 手写配置时，值如果正好是 `<<`，要加引号写成 `"<<"`，不加引号会被当成合并键而丢掉。`Save()` 写出的文件本来就带引号，不受影响。
:::

::: warning 构建标签互斥
`toml_settings`、`yaml_settings` 和 `json_settings` 三个构建标签互斥。一次构建只能选择其中一种非默认配置格式；不传入这些标签时使用默认 INI 格式。
:::
