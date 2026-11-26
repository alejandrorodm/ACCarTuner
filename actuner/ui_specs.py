"""Keep ``ui/ui_car.json`` (the specs shown in game menus) in step with tuning.

Only the power-related specs and curves are rewritten. Top speed and
acceleration are left alone: they depend on aero and grip, which this tool
does not simulate.
"""
from __future__ import annotations

import json
import re
import shutil
from pathlib import Path

DRIVER_MASS_KG = 75  # car.ini TOTALMASS includes the driver; menus show the car alone
BACKUP_SUFFIX = ".bak"
_NUMBER = re.compile(r"\d+(?:[.,]\d+)?")


class UiSpecsError(ValueError):
    pass


def load_ui(raw: bytes) -> dict:
    try:
        text = raw.decode("utf-8-sig")
    except UnicodeDecodeError:
        text = raw.decode("latin-1")
    for candidate in (text, re.sub(r",\s*([}\]])", r"\1", text)):
        try:
            data = json.loads(candidate, strict=False)
        except json.JSONDecodeError:
            continue
        if isinstance(data, dict):
            return data
    raise UiSpecsError("ui_car.json no es un JSON válido")


def _restyle(old, value: str, default_unit: str) -> str:
    """Put ``value`` in place of the number in ``old``, keeping its units and spacing."""
    if isinstance(old, str) and _NUMBER.search(old):
        return _NUMBER.sub(value, old, count=1)
    return f"{value}{default_unit}"


def _curve(points: list, existing: list) -> list:
    as_text = bool(existing) and isinstance(existing[0], list) and existing[0] and isinstance(existing[0][0], str)
    out = []
    for rpm, val in points:
        pair = [int(round(rpm)), int(round(val))]
        out.append([str(v) for v in pair] if as_text else pair)
    return out


def update_specs(data: dict, perf: dict, mass: float | None) -> dict:
    specs = data.get("specs")
    if not isinstance(specs, dict):
        specs = data["specs"] = {}
    hp = int(round(perf["peak_hp"]))
    specs["bhp"] = _restyle(specs.get("bhp"), str(hp), "bhp")
    specs["torque"] = _restyle(specs.get("torque"), str(int(round(perf["peak_nm"]))), "Nm")
    if mass:
        weight = int(round(mass - DRIVER_MASS_KG))
        specs["weight"] = _restyle(specs.get("weight"), str(weight), "kg")
        if hp > 0:
            specs["pwratio"] = _restyle(specs.get("pwratio"), f"{weight / hp:.2f}", "kg/hp")
    for key, src in (("torqueCurve", "torque_curve"), ("powerCurve", "power_curve")):
        if isinstance(data.get(key), list):
            data[key] = _curve(perf[src], data[key])
    return data


def update_ui_file(path: Path, perf: dict, mass: float | None) -> None:
    path = Path(path)
    if not path.is_file():
        raise UiSpecsError("no se encuentra ui/ui_car.json")
    raw = path.read_bytes()
    data = update_specs(load_ui(raw), perf, mass)
    backup = path.with_name(path.name + BACKUP_SUFFIX)
    if not backup.exists():
        shutil.copy2(path, backup)
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
