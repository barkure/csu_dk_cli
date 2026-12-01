"""打卡流程。"""
from __future__ import annotations

import time
from collections.abc import Callable
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone

from . import buildings
from .cas import PasswordRequiredError
from .zhxg import ZhxgClient

OK_CODE = "200"
NO_TASK_CODE = "331"
BUSINESS_CODES = frozenset({OK_CODE, NO_TASK_CODE})
AUTH_CODES = frozenset({"401", "403"})

JITTER_METERS = 30.0
JITTER_ATTEMPTS = 2
VERIFY_DELAYS = (0.0, 2.0, 5.0)
OTHER_DEFAULT_DKDZ = "长沙市"
_SHANGHAI_TZ = timezone(timedelta(hours=8))


@dataclass
class CheckinOutcome:
    status: str
    message: str
    dksj: str | None = None
    window: str = ""
    dkdz: str = ""

    @property
    def exit_code(self) -> int:
        if self.status in {"success", "skipped", "no_task"}:
            return 0
        if self.status == "waiting":
            return 2
        return 1


def _dklb_for_type(lx) -> str:
    return "LX" if str(lx or "") == "2" else "PA"


def _outside_window(data: dict) -> bool:
    reason = str(data.get("bkyy") or "")
    return not data.get("kdk") and any(text in reason for text in ("未到", "不在打卡时间", "不在时间段"))


def _coords_from(state: dict) -> tuple[float, float] | None:
    jd, wd = state.get("jd"), state.get("wd")
    if jd is None or wd is None:
        return None
    try:
        return (float(jd), float(wd))
    except (TypeError, ValueError):
        return None


def _persist_client(state: dict, client: ZhxgClient) -> None:
    state["token"] = client.token
    state["casual"] = client.casual
    state["cookies"] = client.export_cookies()


def _login_with_fallback(
    client: ZhxgClient,
    username: str,
    password: str | None,
    password_provider: Callable[[], str] | None,
) -> None:
    """优先用已有 CAS Cookie 免密换取 token；失效后再使用密码登录。"""
    if client.has_login_cookie():
        try:
            client.login(username, None)
            return
        except PasswordRequiredError:
            pass

    actual_password = password
    if not actual_password and password_provider is not None:
        actual_password = password_provider()
    client.login(username, actual_password)


def _query_status(client: ZhxgClient, dklb: str, state: dict) -> tuple[dict, str]:
    response = client.dk_status(dklb=dklb)
    code = str(response.get("code") or "")
    if code in AUTH_CODES:
        return response, dklb
    data = response.get("data") or {}
    lx = str(data.get("lx") or "")
    if lx:
        state["lx"] = lx
    expected = _dklb_for_type(lx) if lx else dklb
    if expected != dklb:
        return client.dk_status(dklb=expected), expected
    if code not in BUSINESS_CODES:
        alternate = "LX" if dklb == "PA" else "PA"
        fallback = client.dk_status(dklb=alternate)
        fallback_code = str(fallback.get("code") or "")
        if fallback_code in BUSINESS_CODES or fallback_code in AUTH_CODES:
            return fallback, alternate
    return response, dklb


def _jitter_coord(client: ZhxgClient, coord: tuple[float, float],
                  dklb: str, radius: float) -> tuple[float, float]:
    if radius <= 0:
        return coord
    for _ in range(JITTER_ATTEMPTS):
        point = buildings.scatter(coord, radius)
        try:
            judged = buildings.verdict(client, point, dklb)
        except Exception:
            continue
        if judged.get("canDk"):
            return point
    return coord


def _recent_dz(client: ZhxgClient) -> str:
    try:
        today = datetime.now(_SHANGHAI_TZ).strftime("%Y-%m-%d")
        response = client.month_stats(today)
        if str(response.get("code")) != OK_CODE:
            return ""
        rows = (response.get("data") or {}).get("bykq") or []
        valid = [
            row for row in rows
            if isinstance(row, dict) and row.get("dz")
            and today[:7] + "-01" <= str(row.get("rq") or "") <= today
        ]
        return str(max(valid, key=lambda row: row["rq"])["dz"]) if valid else ""
    except Exception:
        return ""


def _confirm_submit(client: ZhxgClient, dklb: str) -> tuple[bool, str | None]:
    for delay in VERIFY_DELAYS:
        if delay > 0:
            time.sleep(delay)
        try:
            response = client.dk_status(dklb=dklb)
        except Exception:
            continue
        if str(response.get("code") or "") == OK_CODE:
            data = response.get("data") or {}
            if data.get("sfydk"):
                return True, data.get("dksj")
    return False, None


def _submit_at(client: ZhxgClient, data: dict, dklb: str,
               coord: tuple[float, float], name: str, window: str) -> CheckinOutcome:
    result = client.submit_dk(
        jd=coord[0],
        wd=coord[1],
        dkbc=data.get("dkbc") or "",
        dkdz=name,
    )
    if str(result.get("code") or "") != OK_CODE:
        return CheckinOutcome(
            status="failed",
            message=f"提交失败：{result.get('message') or str(result)[:160]}",
            window=window,
            dkdz=name,
        )
    confirmed, dksj = _confirm_submit(client, dklb)
    if confirmed:
        return CheckinOutcome(
            status="success",
            message=f"打卡成功（{dksj or '已确认'}）",
            dksj=dksj,
            window=window,
            dkdz=name,
        )
    return CheckinOutcome(
        status="failed",
        message="提交已返回成功，但复核尚未查到已打卡记录，请稍后运行 --status 确认",
        window=window,
        dkdz=name,
    )


def run(
    username: str,
    password: str | None = None,
    state: dict | None = None,
    *,
    status_only: bool = False,
    jitter_meters: float = JITTER_METERS,
    password_provider: Callable[[], str] | None = None,
    client_factory: Callable[..., ZhxgClient] | None = None,
) -> tuple[CheckinOutcome, dict]:
    """执行登录、状态查询与打卡，返回结果和更新后的状态字典。"""
    current = dict(state or {})
    if client_factory is not None:
        client = client_factory(current)
    else:
        client = ZhxgClient(
            casual=current.get("casual"),
            token=current.get("token"),
            cookies=current.get("cookies"),
        )

    dklb = _dklb_for_type(current.get("lx"))
    if not client.token:
        _login_with_fallback(client, username, password, password_provider)
        _persist_client(current, client)

    response: dict = {}
    code = ""
    for attempt in range(2):
        response, dklb = _query_status(client, dklb, current)
        code = str(response.get("code") or "")
        if code in BUSINESS_CODES:
            break
        if code not in AUTH_CODES or attempt == 1:
            break
        _login_with_fallback(client, username, password, password_provider)
        _persist_client(current, client)

    if code == NO_TASK_CODE:
        return CheckinOutcome(status="no_task", message="今日无需打卡", dkdz=current.get("dkdz") or ""), current
    if code != OK_CODE:
        return CheckinOutcome(
            status="failed",
            message=f"业务接口返回异常：{str(response)[:160]}",
            dkdz=current.get("dkdz") or "",
        ), current

    data = response.get("data") or {}
    window = str(data.get("dksjfw") or current.get("dksjfw") or "")
    if window:
        current["dksjfw"] = window
    if data.get("lx") is not None and str(data.get("lx")) != "":
        current["lx"] = str(data["lx"])
    _persist_client(current, client)

    if data.get("sfydk"):
        dksj = data.get("dksj")
        return CheckinOutcome(
            status="skipped",
            message=f"今日已打卡（{dksj or '—'}）",
            dksj=dksj,
            window=window,
            dkdz=current.get("dkdz") or "",
        ), current

    if not data.get("kdk"):
        reason = str(data.get("bkyy") or "未知原因")
        if reason.strip().rstrip("。！!") in {"您无需打卡", "无需打卡"}:
            return CheckinOutcome(
                status="no_task",
                message="今日无需打卡",
                window=window,
                dkdz=current.get("dkdz") or "",
            ), current
        status = "waiting" if _outside_window(data) else "failed"
        return CheckinOutcome(
            status=status,
            message=f"当前不可打卡：{reason}",
            window=window,
            dkdz=current.get("dkdz") or "",
        ), current

    if status_only:
        return CheckinOutcome(
            status="waiting",
            message="今日尚未打卡，当前处于可打卡时段",
            window=window,
            dkdz=current.get("dkdz") or "",
        ), current

    lx = str(data.get("lx") or current.get("lx") or "")
    if lx == "3":
        coord = _coords_from(current) or buildings.base()
        current["jd"], current["wd"] = coord
        target = buildings.scatter(coord, jitter_meters) if jitter_meters > 0 else coord
        name = _recent_dz(client) or current.get("dkdz") or OTHER_DEFAULT_DKDZ
        return _submit_at(client, data, dklb, target, name, window), current

    cached = _coords_from(current)
    location = (client.check_location(*cached, dklb=dklb).get("data") or {}) if cached else {}
    coord = cached if cached and location.get("canDk") else None
    save_coord = coord
    if coord is None:
        coord, school_name, measured, source = buildings.for_student(
            client, current.get("dkdz") or "", dklb
        )
        location = measured
        save_coord = None if source == "base_accepted" else coord
        if school_name:
            current["dkdz"] = school_name
    if location.get("yxMc"):
        current["dkdz"] = str(location["yxMc"])
    if save_coord is not None:
        current["jd"], current["wd"] = save_coord

    if coord is None or not location.get("canDk"):
        dist = location.get("pcMi")
        message = (
            f"位置校验未通过：{location.get('msg') or location.get('reason') or '—'}"
            f"（距 {location.get('yxMc') or '?'} {dist if dist is not None else '?'} 米）"
        )
        if lx == "2":
            message += "；留校学生外出时请在学校 App 申请外出打卡"
        return CheckinOutcome(
            status="failed",
            message=message,
            window=window,
            dkdz=current.get("dkdz") or "",
        ), current

    target = _jitter_coord(client, coord, dklb, jitter_meters)
    name = str(location.get("yxMc") or current.get("dkdz") or "")
    return _submit_at(client, data, dklb, target, name, window), current
