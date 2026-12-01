"""楼栋坐标查询、球面三点交会定位与随机偏移。"""
from __future__ import annotations

import json
import math
import random
from functools import lru_cache
from pathlib import Path

SEED_PATH = Path(__file__).with_name("data") / "buildings.json"

DEFAULT_BASE = (112.936833, 28.157238)
PROBE_RADIUS_M = 3000.0
PROBE_RADIUS_RATIO = 0.05
PROBE_BEARINGS = (0.0, 120.0, 240.0)
LOCATE_ATTEMPTS = 3
VERIFY_MAX_M = 50.0

_R = 6371000.0
_DEG_LAT_M = _R * math.pi / 180.0


def _deg_lon_m(lat: float) -> float:
    return _DEG_LAT_M * math.cos(math.radians(lat))


def shift(point: tuple[float, float], east: float, north: float) -> tuple[float, float]:
    return (point[0] + east / _deg_lon_m(point[1]), point[1] + north / _DEG_LAT_M)


def scatter(point: tuple[float, float], radius_m: float,
            rng: random.Random | None = None) -> tuple[float, float]:
    """在圆盘内按面积均匀随机取点。"""
    if radius_m <= 0:
        return point
    rng = rng or random
    distance_m = radius_m * math.sqrt(rng.random())
    bearing = rng.uniform(0.0, 2 * math.pi)
    return shift(point, distance_m * math.sin(bearing), distance_m * math.cos(bearing))


def distance(a: tuple[float, float], b: tuple[float, float]) -> float:
    lat1, lat2 = math.radians(a[1]), math.radians(b[1])
    h = (math.sin((lat2 - lat1) / 2) ** 2
         + math.cos(lat1) * math.cos(lat2) * math.sin(math.radians(b[0] - a[0]) / 2) ** 2)
    return 2 * _R * math.asin(min(1.0, math.sqrt(h)))


def _coord(value) -> tuple[float, float] | None:
    if isinstance(value, (list, tuple)) and len(value) == 2:
        try:
            return (float(value[0]), float(value[1]))
        except (TypeError, ValueError):
            return None
    return None


@lru_cache(maxsize=1)
def _seed() -> dict:
    try:
        data = json.loads(SEED_PATH.read_text(encoding="utf-8"))
        return data if isinstance(data, dict) else {}
    except (OSError, ValueError):
        return {}


def base() -> tuple[float, float]:
    return _coord(_seed().get("base")) or DEFAULT_BASE


def resolve(school_name: str) -> tuple[float, float] | None:
    name = (school_name or "").strip()
    if not name:
        return None
    points = _seed().get("points")
    if not isinstance(points, dict):
        return None
    return _coord(points.get(name))


def verdict(client, point: tuple[float, float], dklb: str = "PA") -> dict:
    body = client.check_location(point[0], point[1], dklb=dklb)
    data = body.get("data") if str(body.get("code")) == "200" else None
    if not isinstance(data, dict):
        raise RuntimeError("学校接口没有返回定位判定，请稍后重试")
    data.setdefault("fwMi", 300)
    return data


def check(client, point: tuple[float, float], dklb: str = "PA") -> dict:
    data = verdict(client, point, dklb)
    if data.get("pcMi") is None:
        raise RuntimeError("学校接口没有返回定位距离，请稍后重试")
    return data


def _ecef(point: tuple[float, float]) -> tuple[float, float, float]:
    lat, lon = math.radians(point[1]), math.radians(point[0])
    return (_R * math.cos(lat) * math.cos(lon), _R * math.cos(lat) * math.sin(lon), _R * math.sin(lat))


def _geo(vector: tuple[float, float, float]) -> tuple[float, float]:
    x, y, z = vector
    return (math.degrees(math.atan2(y, x)), math.degrees(math.atan2(z, math.hypot(x, y))))


def _solve(points: list[tuple[float, float]], dists: list[float]) -> tuple[float, float]:
    """球面 ECEF 三点交会求解经纬度。"""
    p = [_ecef(point) for point in points]
    chord = [2 * _R * math.sin(d / (2 * _R)) for d in dists]
    rows = []
    for i in (1, 2):
        normal = tuple(2 * (p[i][k] - p[0][k]) for k in range(3))
        rhs = sum(v * v for v in p[i]) - sum(v * v for v in p[0]) + chord[0] ** 2 - chord[i] ** 2
        rows.append((normal, rhs))
    (n1, k1), (n2, k2) = rows
    n1n2 = sum(a * b for a, b in zip(n1, n2, strict=True))
    det = sum(v * v for v in n1) * sum(v * v for v in n2) - n1n2 ** 2
    if det <= 1e-6 * sum(v * v for v in n1) * sum(v * v for v in n2):
        raise RuntimeError("三个探点重合，无法测定坐标")
    along = (
        n1[1] * n2[2] - n1[2] * n2[1],
        n1[2] * n2[0] - n1[0] * n2[2],
        n1[0] * n2[1] - n1[1] * n2[0],
    )
    a = (k1 * sum(v * v for v in n2) - k2 * n1n2) / det
    b = (k2 * sum(v * v for v in n1) - k1 * n1n2) / det
    anchor = tuple(a * n1[k] + b * n2[k] for k in range(3))

    qa = sum(v * v for v in along)
    qb = 2 * sum(x * y for x, y in zip(anchor, along, strict=True))
    qc = sum(v * v for v in anchor) - _R * _R
    disc = qb * qb - 4 * qa * qc
    if disc <= 0:
        roots = [-qb / (2 * qa)]
    else:
        root = math.sqrt(disc)
        roots = [(-qb + root) / (2 * qa), (-qb - root) / (2 * qa)]

    best, best_error = None, None
    for t in roots:
        candidate = _geo(tuple(anchor[k] + t * along[k] for k in range(3)))
        error = max(abs(distance(candidate, point) - d)
                    for point, d in zip(points, dists, strict=True))
        if best_error is None or error < best_error:
            best, best_error = candidate, error
    assert best is not None
    return best


def locate(client, start: tuple[float, float], *,
           radius: float = PROBE_RADIUS_M, dklb: str = "PA") -> tuple[tuple[float, float], str]:
    """通过三点测距与验证定位申报点。"""
    base_point, current = start, radius
    for _ in range(LOCATE_ATTEMPTS):
        points, dists = [], []
        for bearing in PROBE_BEARINGS:
            angle = math.radians(bearing)
            point = shift(base_point, current * math.sin(angle), current * math.cos(angle))
            dists.append(float(check(client, point, dklb)["pcMi"]))
            points.append(point)
        guess = _solve(points, dists)
        verified = check(client, guess, dklb)
        if float(verified["pcMi"]) <= VERIFY_MAX_M:
            return guess, str(verified.get("yxMc") or "")
        base_point = guess
        current = max(PROBE_RADIUS_M, PROBE_RADIUS_RATIO * min(dists))
    raise RuntimeError("未能测定打卡位置，请稍后重试")


def for_student(client, name: str = "", dklb: str = "PA") -> tuple[tuple[float, float], str, dict, str]:
    """返回经学校验证的坐标、地点名称、判定结果和来源。"""
    school_name = (name or "").strip()
    has_name = bool(school_name)
    if school_name:
        cached = resolve(school_name)
        if cached is not None:
            found = verdict(client, cached, dklb)
            if found.get("canDk"):
                return cached, school_name, found, "cache"

    probe = verdict(client, base(), dklb)
    if not school_name:
        school_name = str(probe.get("yxMc") or "")
    if probe.get("canDk") and probe.get("pcMi") is None:
        return base(), school_name, probe, "base_accepted"
    if not has_name:
        cached = resolve(school_name)
        if cached is not None:
            found = verdict(client, cached, dklb)
            if found.get("canDk"):
                return cached, school_name, found, "cache"
    coord, measured = locate(client, base(), dklb=dklb)
    return coord, measured or school_name, check(client, coord, dklb), "located"
