"""Saved versions of a car: full snapshots under ``<car>/tuner_versions/<id>``.

Every version holds the whole data.acd (and ui_car.json), so it can be
restored on its own even if other versions are deleted.
"""
from __future__ import annotations

import json
import re
import shutil
from datetime import datetime
from pathlib import Path

from .acd import pack, unpack
from .store import BACKUP_SUFFIX, CarStore, StoreError
from .tuning import TuningError, performance, read_tuning

VERSIONS_DIR = "tuner_versions"
MAX_NAME = 80
MAX_NOTE = 1000
META = "version.json"
_ID = re.compile(r"^\d{8}-\d{6}(-\d+)?$")


def _now() -> datetime:
    return datetime.now().astimezone()


def _id_key(vid: str):
    date, rest = vid.split("-", 1)
    time_part, _, n = rest.partition("-")
    return (date, time_part, int(n) if n else 1)


def _stats(files: dict[str, bytes]) -> dict | None:
    try:
        tuning = read_tuning(files)
    except TuningError:
        return None
    perf = performance(tuning)
    return {"hp": int(round(perf["peak_hp"])), "nm": int(round(perf["peak_nm"])), "mass": tuning["car"]["mass"]}


def _version_dir(store: CarStore, car: str, vid: str) -> Path:
    path = store.car_dir(car) / VERSIONS_DIR / vid
    if not _ID.match(vid) or not (path / META).is_file():
        raise StoreError(f"versión no encontrada: {vid}")
    return path


def _read_meta(path: Path) -> dict:
    meta = json.loads((path / META).read_text(encoding="utf-8"))
    meta["id"] = path.name
    return meta


def list_versions(store: CarStore, car: str) -> list[dict]:
    root = store.car_dir(car) / VERSIONS_DIR
    if not root.is_dir():
        return []
    out = []
    for entry in root.iterdir():
        if entry.is_dir() and _ID.match(entry.name) and (entry / META).is_file():
            try:
                out.append(_read_meta(entry))
            except (OSError, ValueError):
                continue
    return sorted(out, key=lambda v: _id_key(v["id"]), reverse=True)


def create_version(store: CarStore, car: str, name: str = "", note: str = "", auto: bool = False,
                   now: datetime | None = None) -> dict:
    name, note = (name or "").strip(), (note or "").strip()
    if len(name) > MAX_NAME:
        raise StoreError(f"el nombre de la versión es demasiado largo (máximo {MAX_NAME} caracteres)")
    if len(note) > MAX_NOTE:
        raise StoreError(f"las notas son demasiado largas (máximo {MAX_NOTE} caracteres)")
    data = store.load(car)
    car_dir = store.car_dir(car)
    if not name:
        manual = sum(1 for v in list_versions(store, car) if not v.get("auto"))
        name = f"Versión {manual + 1}"
    now = now or _now()
    root = car_dir / VERSIONS_DIR
    root.mkdir(exist_ok=True)
    base = now.strftime("%Y%m%d-%H%M%S")
    vid, n = base, 2
    while (root / vid).exists():
        vid, n = f"{base}-{n}", n + 1
    path = root / vid
    path.mkdir()
    created = now.isoformat(timespec="seconds")
    if created.endswith("+00:00"):
        created = created[:-6] + "Z"
    meta = {"id": vid, "name": name, "note": note, "created": created, "auto": auto, "stats": _stats(data.files)}
    try:
        (path / "data.acd").write_bytes(pack(data.files, car, data.header))
        ui = car_dir / "ui" / "ui_car.json"
        if ui.is_file():
            shutil.copy2(ui, path / "ui_car.json")
        (path / META).write_text(json.dumps(meta, indent=2, ensure_ascii=False), encoding="utf-8")
    except OSError:
        shutil.rmtree(path, ignore_errors=True)
        raise
    return meta


def _snapshot(store: CarStore, car: str, vid: str):
    path = _version_dir(store, car, vid)
    try:
        meta = _read_meta(path)
        raw = (path / "data.acd").read_bytes()
    except (OSError, ValueError) as exc:
        raise StoreError(f"la versión {vid} está dañada") from exc
    files, header = unpack(raw, car)
    return meta, files, header, path


def version_tuning(store: CarStore, car: str, vid: str) -> tuple[dict, dict | None]:
    meta, files, _, _ = _snapshot(store, car, vid)
    try:
        return meta, read_tuning(files)
    except TuningError:
        return meta, None


def restore_version(store: CarStore, car: str, vid: str) -> None:
    meta, files, header, path = _snapshot(store, car, vid)
    create_version(store, car, f"Antes de restaurar «{meta['name']}»", auto=True)
    current = store.load(car)
    current.files, current.header = files, header
    store.save(current)
    snap_ui = path / "ui_car.json"
    ui = store.car_dir(car) / "ui" / "ui_car.json"
    if not snap_ui.is_file() or not ui.parent.is_dir():
        return
    backup = ui.with_name(ui.name + BACKUP_SUFFIX)
    if ui.is_file() and not backup.is_file():
        shutil.copy2(ui, backup)
    shutil.copy2(snap_ui, ui)


def delete_version(store: CarStore, car: str, vid: str) -> None:
    shutil.rmtree(_version_dir(store, car, vid))
