"""命令行入口。"""
from __future__ import annotations

import argparse
import getpass
import sys

from .checkin import run
from .state import DEFAULT_STATE_PATH, StateStore


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="csu-dk")
    parser.add_argument("-u", "--username", help="学号")
    parser.add_argument("-p", "--password", help="密码（留空则在需要时交互输入）")
    parser.add_argument("--status", action="store_true", help="仅查询今日打卡状态与时段，不提交打卡")
    parser.add_argument("--logout", action="store_true", help="清除本地缓存的登录态和定位信息")
    return parser


def _resolve_username(args: argparse.Namespace, store: StateStore) -> str:
    username = (args.username or "").strip()
    if username:
        return username
    cached = store.last_username()
    if cached:
        return cached
    if sys.stdin.isatty():
        return input("学号：").strip()
    return ""


def _prompt_password() -> str:
    if not sys.stdin.isatty():
        return ""
    return getpass.getpass("密码：")


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    store = StateStore(DEFAULT_STATE_PATH)

    if args.logout:
        target = (args.username or "").strip() or None
        if store.clear(target):
            print(f"已清除本地状态缓存（{target or '全部账号'}）")
        else:
            print("没有可清除的本地状态缓存")
        return 0

    username = _resolve_username(args, store)
    if not username:
        print("错误：未提供学号。请使用 -u/--username 或在交互终端中输入。", file=sys.stderr)
        return 1

    try:
        outcome, updated = run(
            username=username,
            password=args.password or None,
            state=store.load(username),
            status_only=args.status,
            password_provider=_prompt_password,
        )
    except KeyboardInterrupt:
        print("\n已取消", file=sys.stderr)
        return 130
    except Exception as error:
        print(f"失败：{error}", file=sys.stderr)
        return 1

    store.save(username, updated)

    parts = [outcome.message]
    if outcome.dkdz:
        parts.append(f"地点：{outcome.dkdz}")
    if outcome.window:
        parts.append(f"学校时段：{outcome.window}")
    print(" | ".join(parts))
    return outcome.exit_code


if __name__ == "__main__":
    raise SystemExit(main())
