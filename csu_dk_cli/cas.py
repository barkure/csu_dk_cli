"""CAS 登录。"""
from __future__ import annotations

import base64
import re
import secrets
import time

import requests
from bs4 import BeautifulSoup
from Crypto.Cipher import AES
from Crypto.Util.Padding import pad

CAS_BASE = "https://ca.csu.edu.cn/authserver"
UA = (
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 "
    "(KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36"
)

_AES_CHARS = "ABCDEFGHJKMNPQRSTWXYZabcdefhijkmnprstwxyz2345678"
_CAS_ERRORS = {
    "badCredentials": ("密码错误", "密码有误", "用户名或密码错"),
    "inactive": ("未激活",),
    "locked": ("锁定",),
    "captcha": ("验证码",),
    "sessionExpired": ("会话已失效", "会话失效"),
}


class CasError(RuntimeError):
    """CAS 登录相关错误。"""


class PasswordRequiredError(CasError):
    """本地会话已失效，需要提供密码重新登录。"""


class CasIpFrozenError(CasError):
    """本机 IP 被 CAS 风控冻结。"""


def _random_from(chars: str, length: int) -> str:
    return "".join(secrets.choice(chars) for _ in range(length))


def encrypt_password(password: str, salt: str) -> str:
    key = salt.encode()
    if len(key) not in (16, 24, 32):
        raise ValueError(f"pwdEncryptSalt 长度异常：{len(key)}")
    plain = (_random_from(_AES_CHARS, 64) + password).encode()
    cipher = AES.new(key, AES.MODE_CBC, _random_from(_AES_CHARS, 16).encode())
    return base64.b64encode(cipher.encrypt(pad(plain, AES.block_size))).decode()


def input_value(html: str, field_id: str) -> str | None:
    tag = BeautifulSoup(html, "html.parser").find("input", id=field_id)
    value = tag.get("value") if tag else None
    return str(value) if value is not None else None


def error_tip(html: str) -> str | None:
    node = BeautifulSoup(html, "html.parser").select_one("#showErrorTip")
    if not node:
        return None
    return " ".join(node.get_text(" ", strip=True).split()) or None


def detect_ip_frozen(html: str) -> CasIpFrozenError | None:
    text = str(html or "")
    if "IP冻结" in text or "已被冻结" in text:
        detail = re.search(r"您的IP[（(]([^）)]+)[）)]", text)
        suffix = f"（{detail.group(1)}）" if detail else ""
        return CasIpFrozenError(f"学校统一身份认证已冻结本机 IP{suffix}，请稍后再试")
    return None


def classify_error(text: str = "") -> str | None:
    for kind, patterns in _CAS_ERRORS.items():
        if any(pattern in text for pattern in patterns):
            return kind
    return None


def _is_cas_host(url: str) -> bool:
    return url.startswith((CAS_BASE, "https://ca.csu.edu.cn/"))


def _needs_captcha(session: requests.Session, username: str, timeout: int) -> bool:
    try:
        resp = session.get(
            f"{CAS_BASE}/checkNeedCaptcha.htl",
            params={"username": username, "_": int(time.time() * 1000)},
            headers={"user-agent": UA},
            timeout=timeout,
        )
        return bool(resp.ok and resp.json().get("isNeed"))
    except (requests.RequestException, ValueError):
        return False


def cas_login(session: requests.Session, username: str, password: str | None,
              service: str, timeout: int = 20) -> str:
    """登录 CAS 并返回回调页 HTML；若会话 Cookie 有效则免密完成。"""
    login_url = f"{CAS_BASE}/login?service={requests.utils.quote(service, safe='')}"
    first = session.get(login_url, headers={"user-agent": UA}, timeout=timeout)
    frozen = detect_ip_frozen(first.text)
    if frozen:
        raise frozen

    if not _is_cas_host(first.url):
        return first.text

    execution = input_value(first.text, "execution")
    salt = input_value(first.text, "pwdEncryptSalt")
    if not execution or not salt:
        raise CasError("未找到 CAS 登录表单（页面结构可能已变更）")

    if not password:
        raise PasswordRequiredError("登录态已失效，请提供密码重新登录")

    if _needs_captcha(session, username, timeout):
        raise CasError("CAS 要求输入验证码，请先在浏览器登录一次后再试")

    posted = session.post(
        login_url,
        data={
            "username": username,
            "password": encrypt_password(password, salt),
            "captcha": "",
            "execution": execution,
            "_eventId": "submit",
            "cllt": "userNameLogin",
            "dllt": "generalLogin",
            "lt": "",
            "rememberMe": "true",
        },
        headers={"user-agent": UA, "content-type": "application/x-www-form-urlencoded"},
        timeout=timeout,
    )

    frozen = detect_ip_frozen(posted.text)
    if frozen:
        raise frozen

    tip = error_tip(posted.text)
    if tip:
        kind = classify_error(tip)
        if kind == "captcha":
            raise CasError("CAS 要求输入验证码，请先在浏览器登录一次后再试")
        if kind == "badCredentials":
            raise CasError("学号或密码有误，请检查后重试")
        if kind == "inactive":
            raise CasError("账号未激活，请先在学校统一身份认证平台激活")
        if kind == "locked":
            raise CasError("账号已被锁定，请联系学校处理")
        raise CasError(f"CAS 登录失败：{tip}")

    if _is_cas_host(posted.url):
        text = re.sub(r"<script[\s\S]*?</script>", " ", posted.text, flags=re.IGNORECASE)
        snippet = re.sub(r"\s+", " ", re.sub(r"<[^>]*>", " ", text)).strip()
        raise CasError(f"CAS 登录未完成（仍停留在登录页）：{snippet[:160]}")

    return posted.text
