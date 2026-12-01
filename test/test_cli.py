from __future__ import annotations

import base64
import json

from Crypto.Cipher import AES, DES
from Crypto.Util.Padding import unpad

from csu_dk_cli import __main__ as cli
from csu_dk_cli import buildings, cas, checkin, zhxg
from csu_dk_cli.state import StateStore


def test_encrypt_password_roundtrip():
    salt = "1234567890abcdef"
    encrypted = cas.encrypt_password("secret-pw", salt)
    raw = base64.b64decode(encrypted)
    assert len(raw) >= 80
    # Verify AES-CBC ciphertext length is a multiple of block size
    assert len(raw) % AES.block_size == 0


def test_des_encrypt_keeps_utf8_chinese():
    key = "ABCDEFGH12345678"
    payload = {"dkdz": "升华学生公寓13舍", "jd": 112.93}
    hex_ct = zhxg.des_encrypt(payload, key)
    plain = unpad(DES.new(key[:8].encode(), DES.MODE_ECB).decrypt(bytes.fromhex(hex_ct)), DES.block_size)
    assert json.loads(plain.decode("utf-8")) == payload


def test_buildings_trilateration_locates_target():
    target = (112.927611, 28.174210)

    class FakeClient:
        def check_location(self, jd: float, wd: float, dklb: str = "PA") -> dict:
            d = buildings.distance((jd, wd), target)
            return {
                "code": "200",
                "data": {"canDk": d <= 300, "pcMi": round(d, 2), "fwMi": 300, "yxMc": "13舍"},
            }

    coord, name = buildings.locate(FakeClient(), buildings.base())
    assert name == "13舍"
    assert buildings.distance(coord, target) < 20.0


def test_state_store_roundtrip_and_clear(tmp_path):
    store = StateStore(tmp_path / "state.json")
    assert store.last_username() == ""
    store.save("8209210001", {"token": "tok-1", "dkdz": "13舍", "jd": 112.92, "wd": 28.17})
    assert store.last_username() == "8209210001"
    loaded = store.load("8209210001")
    assert loaded["token"] == "tok-1"
    assert loaded["dkdz"] == "13舍"

    assert store.clear("8209210001") is True
    assert store.load("8209210001") == {}
    assert store.last_username() == ""


def test_checkin_success_with_cached_seed_building(monkeypatch):
    monkeypatch.setattr(checkin, "VERIFY_DELAYS", (0.0,))
    submitted = []

    class FakeClient:
        def __init__(self, state):
            self.token = state.get("token")
            self.casual = state.get("casual") or "CASUAL1234567890"
            self.checked_in = False

        def export_cookies(self):
            return [{"name": "CASTGC", "value": "tgt", "domain": "ca.csu.edu.cn", "path": "/"}]

        def has_login_cookie(self):
            return False

        def login(self, username, password=None, captcha_solver=None):
            if password is None:
                raise cas.PasswordRequiredError("need pw")
            assert username == "8209210001"
            assert password == "pw123"
            self.token = "jwt-token"
            return self.token

        def dk_status(self, dklb="PA"):
            assert dklb == "PA"
            return {
                "code": "200",
                "data": {
                    "sfydk": self.checked_in,
                    "kdk": True,
                    "dkbc": "晚归打卡",
                    "dksj": "2026-12-01 21:00:00" if self.checked_in else None,
                    "dksjfw": "20:00-23:30",
                    "lx": "1",
                },
            }

        def check_location(self, jd, wd, dklb="PA"):
            if buildings.distance((jd, wd), buildings.resolve("13舍")) <= 300:
                return {"code": "200", "data": {"canDk": True, "pcMi": 5.0, "fwMi": 300, "yxMc": "13舍"}}
            return {"code": "200", "data": {"canDk": False, "pcMi": 2000.0, "fwMi": 300, "yxMc": "13舍"}}

        def submit_dk(self, jd, wd, dkbc, dkdz="", **_kwargs):
            submitted.append((jd, wd, dkbc, dkdz))
            self.checked_in = True
            return {"code": "200", "message": "ok"}

    outcome, updated = checkin.run(
        "8209210001",
        "pw123",
        {},
        jitter_meters=0,
        client_factory=FakeClient,
    )
    assert outcome.status == "success"
    assert outcome.exit_code == 0
    assert outcome.dkdz == "13舍"
    assert outcome.window == "20:00-23:30"
    assert len(submitted) == 1
    assert submitted[0][2] == "晚归打卡"
    assert updated["token"] == "jwt-token"
    assert updated["dkdz"] == "13舍"


def test_checkin_lx_type_switch_and_waiting_exit_code():
    queried = []

    class FakeClient:
        def __init__(self, state):
            self.token = "valid-token"
            self.casual = "CASUAL1234567890"

        def export_cookies(self):
            return []

        def dk_status(self, dklb="PA"):
            queried.append(dklb)
            if dklb == "PA":
                return {"code": "200", "data": {"lx": "2", "kdk": False, "bkyy": "不在打卡时间段"}}
            return {"code": "200", "data": {"lx": "2", "kdk": False, "bkyy": "未到打卡时间", "dksjfw": "20:00-23:30"}}

    outcome, updated = checkin.run("8209210001", None, {"token": "valid-token"}, client_factory=FakeClient)
    assert queried == ["PA", "LX"]
    assert outcome.status == "waiting"
    assert outcome.exit_code == 2
    assert updated["lx"] == "2"


def test_cli_main_and_logout(tmp_path, monkeypatch, capsys):
    state_file = tmp_path / "state.json"
    monkeypatch.setattr(cli, "DEFAULT_STATE_PATH", state_file)

    def fake_run(username, password, state, **_kwargs):
        return (
            checkin.CheckinOutcome(
                status="skipped",
                message="今日已打卡（21:05:00）",
                window="20:00-23:30",
                dkdz="13舍",
            ),
            {"token": "tok", "dkdz": "13舍"},
        )

    monkeypatch.setattr(cli, "run", fake_run)
    rc = cli.main(["-u", "8209210001"])
    assert rc == 0
    out = capsys.readouterr().out
    assert "今日已打卡" in out
    assert "13舍" in out

    rc_logout = cli.main(["--logout"])
    assert rc_logout == 0
    assert not state_file.exists()
