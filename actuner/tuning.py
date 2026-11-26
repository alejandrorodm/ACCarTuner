"""Tuning model: the editable subset of a car's physics.

``read_tuning`` turns raw data files into a plain dict; ``apply_tuning``
writes a (possibly edited) dict back, touching only values that changed.
"""
from __future__ import annotations

import re

from .ini import IniDoc
from .lut import format_lut, parse_lut

ENCODING = "latin-1"
TRACTION_TYPES = ("RWD", "FWD", "AWD", "AWD2")
MAX_GEARS = 10


class TuningError(ValueError):
    pass


# (model key, section, ini key)
ENGINE_FIELDS = [
    ("limiter", "ENGINE_DATA", "LIMITER"),
    ("minimum", "ENGINE_DATA", "MINIMUM"),
    ("inertia", "ENGINE_DATA", "INERTIA"),
    ("limiter_hz", "ENGINE_DATA", "LIMITER_HZ"),
    ("rpm_damage_threshold", "DAMAGE", "RPM_THRESHOLD"),
    ("turbo_damage_threshold", "DAMAGE", "TURBO_BOOST_THRESHOLD"),
]
TURBO_FIELDS = [
    ("max_boost", "MAX_BOOST"),
    ("wastegate", "WASTEGATE"),
    ("display_max_boost", "DISPLAY_MAX_BOOST"),
    ("reference_rpm", "REFERENCE_RPM"),
    ("gamma", "GAMMA"),
    ("lag_up", "LAG_UP"),
    ("lag_dn", "LAG_DN"),
]
DRIVETRAIN_FIELDS = [
    ("final", "GEARS", "FINAL"),
    ("reverse", "GEARS", "GEAR_R"),
    ("shift_up_ms", "GEARBOX", "CHANGE_UP_TIME"),
    ("shift_dn_ms", "GEARBOX", "CHANGE_DN_TIME"),
    ("diff_power", "DIFFERENTIAL", "POWER"),
    ("diff_coast", "DIFFERENTIAL", "COAST"),
    ("diff_preload", "DIFFERENTIAL", "PRELOAD"),
    ("clutch_max_torque", "CLUTCH", "MAX_TORQUE"),
    ("auto_shift_up", "AUTO_SHIFTER", "UP"),
    ("auto_shift_down", "AUTO_SHIFTER", "DOWN"),
]
CAR_FIELDS = [
    ("mass", "BASIC", "TOTALMASS"),
    ("fuel", "FUEL", "FUEL"),
    ("max_fuel", "FUEL", "MAX_FUEL"),
]


def _text(files: dict[str, bytes], name: str) -> str:
    if name not in files:
        raise TuningError(f"{name} no está en los datos del coche")
    return files[name].decode(ENCODING)


def _fix_text(text: str) -> str:
    """Files are read as latin-1 to keep bytes intact; show UTF-8 text correctly."""
    try:
        return text.encode(ENCODING).decode("utf-8")
    except UnicodeError:
        return text


def _turbo_sections(doc: IniDoc) -> list[str]:
    found = [s for s in doc.sections() if re.fullmatch(r"TURBO_\d+", s)]
    return sorted(found, key=lambda s: int(s.split("_")[1]))


def _power_file(engine: IniDoc) -> str:
    return (engine.get("HEADER", "POWER_CURVE") or "power.lut").strip()


def _read_fields(doc: IniDoc, fields) -> dict:
    return {key: doc.get_float(section, ini_key) for key, section, ini_key in fields}


def _tyre_radius(files: dict[str, bytes]) -> dict:
    if "tyres.ini" not in files:
        return {"front": None, "rear": None}
    doc = IniDoc(_text(files, "tyres.ini"))
    return {"front": doc.get_float("FRONT", "RADIUS"), "rear": doc.get_float("REAR", "RADIUS")}


def read_tuning(files: dict[str, bytes]) -> dict:
    engine = IniDoc(_text(files, "engine.ini"))
    drive = IniDoc(_text(files, "drivetrain.ini"))
    car = IniDoc(_text(files, "car.ini"))

    power_name = _power_file(engine)
    curve = parse_lut(_text(files, power_name)) if power_name in files else []

    count = int(drive.get_float("GEARS", "COUNT", 0) or 0)
    gears = [drive.get_float("GEARS", f"GEAR_{i}") for i in range(1, count + 1)]

    return {
        "engine": {
            **_read_fields(engine, ENGINE_FIELDS),
            "power_curve_file": power_name,
            "power_curve": [list(p) for p in curve],
            "turbos": [
                {key: engine.get_float(section, ini_key) for key, ini_key in TURBO_FIELDS}
                for section in _turbo_sections(engine)
            ],
        },
        "drivetrain": {
            **_read_fields(drive, DRIVETRAIN_FIELDS),
            "traction": (drive.get("TRACTION", "TYPE") or "RWD").upper(),
            "gears": gears,
        },
        "car": {
            **_read_fields(car, CAR_FIELDS),
            "screen_name": _fix_text(car.get("INFO", "SCREEN_NAME") or ""),
        },
        "tyres": {"radius": _tyre_radius(files)},
    }


def _num(value, label: str, *, positive: bool = False) -> float:
    try:
        number = float(value)
    except (TypeError, ValueError) as exc:
        raise TuningError(f"{label}: debe ser un número") from exc
    if number != number or number in (float("inf"), float("-inf")):
        raise TuningError(f"{label}: debe ser un número finito")
    if positive and number <= 0:
        raise TuningError(f"{label}: debe ser mayor que 0")
    return number


def _set_if_changed(doc: IniDoc, section: str, key: str, value, label: str) -> None:
    if value is None:
        return
    number = _num(value, label)
    current = doc.get_float(section, key)
    if current is not None and abs(current - number) < 1e-9:
        return
    doc.set(section, key, int(number) if number.is_integer() else number)


def _apply_fields(doc: IniDoc, data: dict, fields) -> None:
    for key, section, ini_key in fields:
        if key in data:
            _set_if_changed(doc, section, ini_key, data[key], key)


def _validate(t: dict) -> None:
    eng, drv = t.get("engine", {}), t.get("drivetrain", {})
    if eng.get("limiter") is not None and eng.get("minimum") is not None:
        if _num(eng["limiter"], "limitador") <= _num(eng["minimum"], "ralentí"):
            raise TuningError("el limitador debe estar por encima del ralentí")
    curve = eng.get("power_curve")
    if curve is not None:
        if len(curve) < 2:
            raise TuningError("la curva de potencia necesita al menos 2 puntos")
        rpms = [_num(p[0], "rpm de la curva") for p in curve]
        for p in curve:
            _num(p[1], "torque de la curva")
        if any(b <= a for a, b in zip(rpms, rpms[1:])):
            raise TuningError("las rpm de la curva de potencia deben ir en orden creciente, sin repetirse")
    gears = drv.get("gears")
    if gears is not None:
        if not 1 <= len(gears) <= MAX_GEARS:
            raise TuningError(f"el número de marchas debe estar entre 1 y {MAX_GEARS}")
        for i, g in enumerate(gears, 1):
            _num(g, f"marcha {i}", positive=True)
    if drv.get("final") is not None:
        _num(drv["final"], "grupo final", positive=True)
    traction = drv.get("traction")
    if traction is not None and traction.upper() not in TRACTION_TYPES:
        raise TuningError(f"la tracción debe ser una de estas: {', '.join(TRACTION_TYPES)}")
    mass = t.get("car", {}).get("mass")
    if mass is not None:
        _num(mass, "masa", positive=True)


def apply_tuning(files: dict[str, bytes], tuning: dict) -> dict[str, bytes]:
    """Return a new file map with the tuning applied. Input is not mutated."""
    _validate(tuning)
    out = dict(files)
    eng_t = tuning.get("engine", {})
    drv_t = tuning.get("drivetrain", {})
    car_t = tuning.get("car", {})

    engine = IniDoc(_text(files, "engine.ini"))
    _apply_fields(engine, eng_t, ENGINE_FIELDS)
    for section, turbo in zip(_turbo_sections(engine), eng_t.get("turbos") or []):
        for key, ini_key in TURBO_FIELDS:
            if key in turbo:
                _set_if_changed(engine, section, ini_key, turbo[key], f"{section} {key}")
    out["engine.ini"] = str(engine).encode(ENCODING)

    curve = eng_t.get("power_curve")
    if curve is not None:
        name = _power_file(engine)
        new_points = [(float(r), float(t)) for r, t in curve]
        old_points = parse_lut(files[name].decode(ENCODING)) if name in files else None
        if new_points != old_points:
            out[name] = format_lut(new_points).encode(ENCODING)

    drive = IniDoc(_text(files, "drivetrain.ini"))
    _apply_fields(drive, drv_t, DRIVETRAIN_FIELDS)
    traction = drv_t.get("traction")
    if traction and traction.upper() != (drive.get("TRACTION", "TYPE") or "").upper():
        drive.set("TRACTION", "TYPE", traction.upper())
    gears = drv_t.get("gears")
    if gears is not None:
        old_count = int(drive.get_float("GEARS", "COUNT", 0) or 0)
        if len(gears) != old_count:
            drive.set("GEARS", "COUNT", len(gears))
        for i, ratio in enumerate(gears, 1):
            if drive.get("GEARS", f"GEAR_{i}") is None:
                prev = f"GEAR_{i - 1}" if i > 1 else "GEAR_R"
                drive.set("GEARS", f"GEAR_{i}", _num(ratio, f"marcha {i}"), after=prev)
            else:
                _set_if_changed(drive, "GEARS", f"GEAR_{i}", ratio, f"marcha {i}")
        for i in range(len(gears) + 1, old_count + 1):
            drive.remove("GEARS", f"GEAR_{i}")
    out["drivetrain.ini"] = str(drive).encode(ENCODING)

    car = IniDoc(_text(files, "car.ini"))
    _apply_fields(car, car_t, CAR_FIELDS)
    out["car.ini"] = str(car).encode(ENCODING)

    return out


HP_FACTOR = 7120.9  # Nm * rpm / HP_FACTOR = mechanical hp


def boost_at(rpm: float, turbos: list[dict]) -> float:
    """Estimated total boost (bar) at ``rpm``; mirrors the web UI formula."""
    total = 0.0
    for tb in turbos or []:
        max_boost, ref = tb.get("max_boost"), tb.get("reference_rpm")
        if not max_boost or not ref:
            continue
        boost = max_boost * min(1.0, (max(rpm, 0) / ref) ** (tb.get("gamma") or 1))
        if tb.get("wastegate"):
            boost = min(boost, tb["wastegate"])
        total += boost
    return total


def performance(tuning: dict) -> dict:
    """Boost-adjusted torque/power curves up to the limiter, plus their peaks."""
    eng = tuning["engine"]
    limiter = eng.get("limiter")
    points = [
        (rpm, nm * (1 + boost_at(rpm, eng.get("turbos"))))
        for rpm, nm in eng.get("power_curve") or []
        if rpm >= 0
    ]
    in_range = [p for p in points if not limiter or p[0] <= limiter] or points
    torque = [[r, n] for r, n in in_range]
    power = [[r, n * r / HP_FACTOR] for r, n in in_range]
    return {
        "torque_curve": torque,
        "power_curve": power,
        "peak_nm": max((n for _, n in torque), default=0.0),
        "peak_hp": max((h for _, h in power), default=0.0),
    }
