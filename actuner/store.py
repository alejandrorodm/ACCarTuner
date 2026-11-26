"""Filesystem access to Assetto Corsa car folders."""
from __future__ import annotations

import os
import re
import shutil
from dataclasses import dataclass
from pathlib import Path

from .acd import read_acd, write_acd
from .tuning import performance
from .ui_specs import UiSpecsError, load_ui, update_ui_file

BACKUP_SUFFIX = ".bak"
_SAFE_NAME = re.compile(r"^[^/\\\x00]+$")


class StoreError(ValueError):
    pass


@dataclass
class CarData:
    name: str
    source: str  # "acd" or "folder"
    files: dict[str, bytes]
    header: bytes = b""


AC_CARS = Path("steamapps/common/assettocorsa/content/cars")
_VDF_PATH = re.compile(r'"path"\s+"((?:[^"\\]|\\.)*)"')


def steam_roots() -> list[Path]:
    home = Path.home()
    return [
        Path("C:/Program Files (x86)/Steam"),
        Path("C:/Program Files/Steam"),
        home / ".steam/steam",
        home / ".local/share/Steam",
    ]


def steam_library_cars_dirs(roots: list[Path]) -> list[Path]:
    """AC cars folders in every Steam library listed by ``libraryfolders.vdf``."""
    found: list[Path] = []
    for root in roots:
        libraries = [Path(root)]
        vdf = Path(root) / "steamapps" / "libraryfolders.vdf"
        try:
            text = vdf.read_text(encoding="utf-8", errors="replace")
        except OSError:
            text = ""
        libraries += [Path(m.replace("\\\\", "\\")) for m in _VDF_PATH.findall(text)]
        for lib in libraries:
            cars = lib / AC_CARS
            if cars.is_dir() and all(cars.resolve() != f.resolve() for f in found):
                found.append(cars)
    return found


def default_cars_dirs() -> list[Path]:
    return steam_library_cars_dirs(steam_roots())


class CarStore:
    def __init__(self, cars_dir: Path):
        self.cars_dir = Path(cars_dir).resolve()
        if not self.cars_dir.is_dir():
            raise StoreError(f"no se encuentra la carpeta de coches: {self.cars_dir}")

    # -- paths -------------------------------------------------------------
    def car_dir(self, name: str) -> Path:
        if not _SAFE_NAME.match(name) or name in (".", ".."):
            raise StoreError(f"nombre de coche no válido: {name!r}")
        path = self.cars_dir / name
        if path.parent != self.cars_dir or not path.is_dir():
            raise StoreError(f"coche no encontrado: {name}")
        return path

    @staticmethod
    def _safe_file(name: str) -> str:
        if not _SAFE_NAME.match(name) or name in (".", ".."):
            raise StoreError(f"nombre de archivo no válido: {name!r}")
        return name

    # -- listing -----------------------------------------------------------
    def list_cars(self) -> list[dict]:
        cars = []
        for entry in sorted(self.cars_dir.iterdir(), key=lambda p: p.name.lower()):
            if not entry.is_dir():
                continue
            has_acd = (entry / "data.acd").is_file()
            has_folder = (entry / "data").is_dir()
            if not (has_acd or has_folder):
                continue
            name, brand = _ui_info(entry)
            cars.append({
                "id": entry.name,
                "name": name or entry.name,
                "source": "acd" if has_acd else "folder",
                "has_backup": (entry / f"data.acd{BACKUP_SUFFIX}").is_file(),
                "brand": brand,
                "has_badge": (entry / "ui" / "badge.png").is_file(),
            })
        return cars

    # -- loading -----------------------------------------------------------
    def load(self, name: str) -> CarData:
        path = self.car_dir(name)
        acd = path / "data.acd"
        if acd.is_file():
            files, header = read_acd(acd)
            return CarData(name, "acd", files, header)
        folder = path / "data"
        if folder.is_dir():
            files = {f.name: f.read_bytes() for f in sorted(folder.iterdir()) if f.is_file()}
            return CarData(name, "folder", files)
        raise StoreError(f"{name} no tiene data.acd ni carpeta data")

    # -- saving ------------------------------------------------------------
    def save(self, car: CarData) -> None:
        """Write back to wherever the data came from, keeping one backup."""
        path = self.car_dir(car.name)
        if car.source == "acd":
            acd = path / "data.acd"
            backup = path / f"data.acd{BACKUP_SUFFIX}"
            if acd.is_file() and not backup.exists():
                shutil.copy2(acd, backup)
            tmp = acd.with_suffix(".acd.tmp")
            write_acd(tmp, car.files, car.header)
            os.replace(tmp, acd)
        else:
            self._write_folder(path / "data", car.files)

    def export_folder(self, name: str) -> Path:
        """Unpack data.acd into the car's ``data`` folder."""
        car = self.load(name)
        target = self.car_dir(name) / "data"
        self._write_folder(target, car.files)
        return target

    def _write_folder(self, folder: Path, files: dict[str, bytes]) -> None:
        folder.mkdir(exist_ok=True)
        for fname, data in files.items():
            (folder / self._safe_file(fname)).write_bytes(data)

    def restore_backup(self, name: str) -> None:
        path = self.car_dir(name)
        backup = path / f"data.acd{BACKUP_SUFFIX}"
        if not backup.is_file():
            raise StoreError("no hay copia de seguridad que restaurar")
        shutil.copy2(backup, path / "data.acd")
        ui_backup = path / "ui" / f"ui_car.json{BACKUP_SUFFIX}"
        if ui_backup.is_file():
            shutil.copy2(ui_backup, path / "ui" / "ui_car.json")

    def update_ui(self, name: str, tuning: dict) -> str | None:
        """Refresh in-game specs. Returns a warning instead of failing the save."""
        try:
            update_ui_file(self.car_dir(name) / "ui" / "ui_car.json",
                           performance(tuning), tuning.get("car", {}).get("mass"))
        except (UiSpecsError, OSError) as exc:
            return f"No se actualizaron los datos del menú del juego: {exc}"
        return None


_UI_NAME = re.compile(r'"name"\s*:\s*"([^"]*)"')
_UI_BRAND = re.compile(r'"brand"\s*:\s*"([^"]*)"')


def _ui_info(car_dir: Path) -> tuple[str | None, str]:
    """Display name and brand from ui/ui_car.json."""
    ui = car_dir / "ui" / "ui_car.json"
    if not ui.is_file():
        return None, ""
    raw = ui.read_bytes()
    try:
        data = load_ui(raw)
    except UiSpecsError:
        text = raw.decode("utf-8", errors="replace")
        name, brand = _UI_NAME.search(text), _UI_BRAND.search(text)
        return (name.group(1) if name else None), (brand.group(1).strip() if brand else "")
    name, brand = data.get("name"), data.get("brand")
    return (name if isinstance(name, str) and name else None), (brand.strip() if isinstance(brand, str) else "")
