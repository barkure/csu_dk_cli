"""本地状态缓存（保存登录 Cookie、token 与已测坐标，不保存密码）。"""
from __future__ import annotations

import contextlib
import json
import os
from pathlib import Path

DEFAULT_STATE_PATH = Path.home() / ".csu_dk" / "state.json"


def _harden_dir(path: Path) -> None:
    if os.name == "posix":
        with contextlib.suppress(OSError):
            os.chmod(path, 0o700)


def _harden_file(path: Path) -> None:
    if os.name == "posix":
        with contextlib.suppress(OSError):
            os.chmod(path, 0o600)


class StateStore:
    def __init__(self, path: Path | None = None):
        self.path = path

    def _read_all(self) -> dict:
        if self.path is None or not self.path.exists():
            return {}
        try:
            data = json.loads(self.path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            return {}
        return data if isinstance(data, dict) else {}

    def _write_all(self, data: dict) -> None:
        if self.path is None:
            return
        self.path.parent.mkdir(parents=True, exist_ok=True)
        _harden_dir(self.path.parent)
        tmp = self.path.with_suffix(".tmp")
        tmp.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        _harden_file(tmp)
        tmp.replace(self.path)
        _harden_file(self.path)

    def last_username(self) -> str:
        return str(self._read_all().get("last_username") or "").strip()

    def load(self, username: str) -> dict:
        accounts = self._read_all().get("accounts")
        if isinstance(accounts, dict):
            entry = accounts.get(username)
            if isinstance(entry, dict):
                return dict(entry)
        return {}

    def save(self, username: str, state: dict) -> None:
        if self.path is None:
            return
        data = self._read_all()
        accounts = data.get("accounts")
        if not isinstance(accounts, dict):
            accounts = {}
        accounts[username] = dict(state)
        data["accounts"] = accounts
        data["last_username"] = username
        self._write_all(data)

    def clear(self, username: str | None = None) -> bool:
        if self.path is None or not self.path.exists():
            return False
        if not username:
            self.path.unlink(missing_ok=True)
            return True
        data = self._read_all()
        accounts = data.get("accounts")
        if not isinstance(accounts, dict) or username not in accounts:
            return False
        del accounts[username]
        if data.get("last_username") == username:
            data["last_username"] = next(iter(accounts), "")
        self._write_all(data)
        return True
