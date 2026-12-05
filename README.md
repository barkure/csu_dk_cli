# csu-dk-cli

## macOS / Linux

安装：

```sh
curl -fsSL https://ssuu.us/csudk/sh/install.sh | sh
```

卸载：

```sh
curl -fsSL https://ssuu.us/csudk/sh/uninstall.sh | sh
```

## Windows

安装（PowerShell）：

```powershell
powershell -ExecutionPolicy ByPass -c "irm https://ssuu.us/csudk/pwsh/install.ps1 | iex"
```

卸载：

```powershell
powershell -ExecutionPolicy ByPass -c "irm https://ssuu.us/csudk/pwsh/uninstall.ps1 | iex"
```

## 说明

- 安装时可设置每日打卡时间（默认 `20:05`），系统会在设定时间及 30 分钟后各执行一次（已打过自动跳过）。
- 需修改账号、密码或打卡时间时，重新执行安装命令即可。

## 许可证

[MIT](LICENSE)
