"""智慧学工（zhxg.csu.edu.cn）客户端与 DES-ECB 加密。"""
from __future__ import annotations

import http.cookiejar
import json
import re
import secrets
import string
from urllib.parse import quote

import requests
from Crypto.Cipher import DES
from Crypto.Util.Padding import pad

from .cas import UA, cas_login

ORIGIN = "https://zhxg.csu.edu.cn"
CAS_CALLBACK = f"{ORIGIN}/fdcwonsun/caslogin_h5.jsp"
API_SYS = f"{ORIGIN}/znzhxgpt/basesys"
API_QXJ = f"{ORIGIN}/znzhxgpt/qxj"
APP_CODE = "znzhxgpt"

_CASUAL_CHARS = string.ascii_uppercase + string.ascii_lowercase + string.digits


class ZhxgError(RuntimeError):
    """智慧学工业务接口错误。"""


def des_encrypt(payload: object, key: str) -> str:
    """DES-ECB(JSON, casual) 的十六进制密文；必须 ensure_ascii=False 以对齐前端 JSON.stringify。"""
    body = json.dumps(payload, separators=(",", ":"), ensure_ascii=False).encode()
    cipher = DES.new(key.encode()[:8], DES.MODE_ECB)
    return cipher.encrypt(pad(body, DES.block_size)).hex()


def generate_casual(length: int = 16) -> str:
    return "".join(secrets.choice(_CASUAL_CHARS) for _ in range(length))


def dump_cookies(session: requests.Session) -> list[dict]:
    return [
        {
            "name": cookie.name,
            "value": cookie.value,
            "domain": cookie.domain,
            "path": cookie.path or "/",
            "secure": bool(cookie.secure),
            "expires": cookie.expires,
        }
        for cookie in session.cookies
    ]


def load_cookies(session: requests.Session, items: list[dict] | None) -> None:
    if not isinstance(items, list):
        return
    for item in items:
        if not isinstance(item, dict) or not item.get("name"):
            continue
        domain = str(item.get("domain") or "")
        session.cookies.set_cookie(http.cookiejar.Cookie(
            version=0,
            name=str(item["name"]),
            value=str(item.get("value") or ""),
            port=None,
            port_specified=False,
            domain=domain,
            domain_specified=bool(domain),
            domain_initial_dot=domain.startswith("."),
            path=str(item.get("path") or "/"),
            path_specified=True,
            secure=bool(item.get("secure")),
            expires=item.get("expires"),
            discard=item.get("expires") is None,
            comment=None,
            comment_url=None,
            rest={},
            rfc2109=False,
        ))


class ZhxgClient:
    def __init__(self, session: requests.Session | None = None, casual: str | None = None,
                 token: str | None = None, cookies: list[dict] | None = None,
                 timeout: int = 20):
        self.session = session or requests.Session()
        if cookies:
            load_cookies(self.session, cookies)
        self.casual = casual or generate_casual(16)
        self.token = token or None
        self.timeout = timeout

    def export_cookies(self) -> list[dict]:
        return dump_cookies(self.session)

    def has_login_cookie(self) -> bool:
        return any(cookie.name.upper() == "CASTGC" for cookie in self.session.cookies)

    def login(self, username: str, password: str | None = None) -> str:
        html = cas_login(self.session, username, password, CAS_CALLBACK, timeout=self.timeout)
        return self._exchange_callback(html)

    def _exchange_callback(self, html: str) -> str:
        uid = re.search(r"var\s+uid\s*=\s*'([^']*)'", html) or re.search(r'var\s+uid\s*=\s*"([^"]*)"', html)
        lzc = re.search(r"var\s+lzc\s*=\s*'([^']*)'", html) or re.search(r'var\s+lzc\s*=\s*"([^"]*)"', html)
        if not uid:
            raise ZhxgError("CAS 回调页未返回 uid")

        resp = self.session.post(
            f"{API_SYS}/rbac-yh/login-other",
            json={
                "tyrzpt": "1",
                "channeld": "1",
                "yhzh": quote(quote(uid.group(1)), safe=""),
                "lzc": quote(quote(lzc.group(1) if lzc else ""), safe=""),
                "caasual": self.casual,
            },
            headers={
                "user-agent": UA,
                "content-type": "application/json; charset=utf-8",
                "deviceType": "4",
            },
            timeout=self.timeout,
        )
        try:
            data = resp.json()
        except ValueError:
            data = {}
        token = (data.get("data") or {}).get("token")
        if not token:
            raise ZhxgError(f"换取业务 token 失败：{json.dumps(data, ensure_ascii=False)[:200]}")
        self.token = token
        return token

    def _headers(self) -> dict[str, str]:
        return {
            "user-agent": UA,
            "content-type": "application/json; charset=utf-8",
            "deviceType": "4",
            "Authorization": self.token or "",
            "token": self.token or "",
            "AppCode": APP_CODE,
        }

    def post(self, path: str, payload: dict) -> dict:
        resp = self.session.post(
            f"{API_QXJ}{path}",
            data=des_encrypt(payload, self.casual),
            headers=self._headers(),
            timeout=self.timeout,
        )
        try:
            return resp.json()
        except ValueError:
            return {"code": f"HTTP {resp.status_code}", "message": resp.text[:200], "data": None}

    def dk_status(self, dklb: str = "PA") -> dict:
        return self.post("/qxj-padkglxx/queryKqDkbc", {"paramsData": {"dklb": dklb}})

    def check_location(self, jd: float, wd: float, dklb: str = "PA") -> dict:
        return self.post("/qxj-padkglxx/jcqqwzsjsfndk", {"paramsData": {"jd": jd, "wd": wd, "dklb": dklb}})

    def submit_dk(self, jd: float, wd: float, dkbc: str, dkdz: str = "",
                  smsy: str = "", smfj: str = "", sfwcdk: int = 0) -> dict:
        return self.post("/qxj-padkglxx/xspadk", {
            "jd": jd,
            "wd": wd,
            "dkbc": dkbc,
            "dkdz": dkdz,
            "smsy": smsy,
            "smfj": smfj,
            "sfwcdk": sfwcdk,
        })

    def month_stats(self, rq: str, dklb: str = "PA") -> dict:
        return self.post("/qxj-padkglxx/queryPadkKqAyListByXh", {"paramsData": {"rq": rq, "dklb": dklb}})
