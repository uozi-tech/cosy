# 热更新

你可以直接修改当前项目和 Cosy 包内的 settings 中的结构体字段的值。

如果需要将更新的设置持久化，可以使用 `func Save() (err error)`。

::: info 配置格式注意事项
Cosy 支持四种配置格式：INI（默认）、TOML（使用 `toml_settings` 构建标签）、YAML（使用 `yaml_settings` 构建标签）和 JSON（使用 `json_settings` 构建标签）。

在使用 INI 格式时，`MapTo` 和 `ReflectFrom` 函数完全可用。

在使用 TOML、YAML 或 JSON 格式时，`MapTo` 和 `ReflectFrom` 函数仅为兼容性保留，但没有实际功能，因为这些格式的实现直接操作结构体指针。
:::

## 示例
```go
package main

import (
    "github.com/uozi-tech/cosy/logger"
    "github.com/uozi-tech/cosy/settings"
)

func main() {
    // 直接修改设置
    settings.ServerSettings.Port = 8080

    // 保存设置 (兼容所有配置格式)
    err := settings.Save()
    if err != nil {
        logger.Error(err)
        return
    }
}
```

## 保存的行为

以下行为自 v1.38.0 起生效，四种配置格式一致。

### 来自环境变量的值

`Save()` 不会把来自环境变量的值写进配置文件，以免密码等内容落盘。对应的字段在文件里保持原来的值，文件里没有时写入默认值。

如果程序在运行时把该字段改成了别的值，则会保存新值。但环境变量的优先级更高，下次启动时仍以环境变量为准。判断以字段为单位，切片和 map 视为一个整体。

### 文件权限

- 已有的配置文件保留原来的权限，此前总是改成 `0644`。
- 新建的配置文件权限为 `0600`，只有运行程序的用户可以读取。如果其他用户也要读取，请在部署时创建好文件并设置权限。

### 无法写入的值

写入前会检查内容能否原样读回，不能时 `Save()` 返回错误，文件保持不变。INI 和 YAML 有少量字符串无法表示：

- INI：含有换行，且同时含有反引号和 `"""` 的部分字符串；以及含有 `%(name)s`，且 `name` 是同一配置段中的键的字符串，因为读取时它会被替换成那个键的值。
- YAML：以制表符开头的部分多行字符串。

INI 格式中，以反斜杠结尾的值（例如 `C:\logs\`）和含有 `"""` 的多行字符串现在可以正确保存，此前会破坏后面的配置。

### 错误处理

`Save()` 出错时总是返回错误。此前使用 INI 格式时，部分错误会直接结束进程。`ReflectFrom` 现在也返回错误。

## 重新读取

`func Reload() error` 重新读取配置文件：

- TOML、YAML 和 JSON 格式会更新已注册的结构体。自 v1.38.0 起，环境变量的值仍然优先，此前会被文件里的值覆盖。
- INI 格式只更新 `settings.Conf`，不修改结构体，需要时用 `MapTo` 更新。

自 v1.38.0 起，`Init`、`Reload`、`Save` 和 `ProtectedFill` 之间互斥，可以并发调用。直接读写结构体字段不受保护，并发修改时请自行加锁。

## 使用构建标签选择配置格式

可以在构建时通过标签选择使用哪种配置格式：

```bash
# 使用默认的 INI 格式
go build

# 使用 TOML 格式
go build -tags toml_settings

# 使用 YAML 格式
go build -tags yaml_settings

# 使用 JSON 格式
go build -tags json_settings
```

::: warning 构建标签互斥
`toml_settings`、`yaml_settings` 和 `json_settings` 三个构建标签互斥。一次构建只能选择其中一种非默认配置格式；不传入这些标签时使用默认 INI 格式。
:::
