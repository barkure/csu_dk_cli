# csu-dk-cli

## 使用

校园网环境下：

```bash
uv sync
uv run csu-dk
```

首次运行输入学号和密码，登录态与定位坐标保存在 `~/.csu_dk/state.json`（不保存密码），后续运行直接复用。

```bash
uv run csu-dk --status   # 仅查询状态
uv run csu-dk --logout   # 清除本地状态
uv run csu-dk --help     # 查看全部参数
```

退出码：`0` 成功/已打/无需打卡，`2` 不在打卡时段，`1` 失败。

## 许可证

[MIT](LICENSE)
