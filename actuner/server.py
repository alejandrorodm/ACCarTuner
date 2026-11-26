"""Local HTTP server exposing a JSON API and the web UI."""
from __future__ import annotations

import json
import mimetypes
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import unquote, urlparse

from .acd import AcdError
from .store import CarStore, StoreError
from .tuning import ENCODING, TuningError, apply_tuning, read_tuning
from .ui_specs import UiSpecsError, load_ui
from . import versions

WEB_DIR = Path(__file__).parent / "web"
MAX_BODY = 8 * 1024 * 1024


def car_payload(store: CarStore, name: str) -> dict:
    car = store.load(name)
    path = store.car_dir(name)
    payload = {
        "id": name,
        "source": car.source,
        "files": list(car.files),
        "has_backup": (path / "data.acd.bak").is_file(),
        "tuning": None,
        "tuning_error": None,
        "ui_specs": _ui_specs(path / "ui" / "ui_car.json"),
        "ui_warning": None,
    }
    try:
        payload["tuning"] = read_tuning(car.files)
    except TuningError as exc:
        payload["tuning_error"] = str(exc)
    return payload


def _ui_specs(path: Path) -> dict | None:
    if not path.is_file():
        return None
    try:
        specs = load_ui(path.read_bytes()).get("specs")
    except UiSpecsError:
        return None
    return specs if isinstance(specs, dict) else None


class NeedsSetup(Exception):
    """No cars folder chosen yet."""


class AppState:
    def __init__(self, store: CarStore | None, on_cars_dir=None):
        self._store = store
        self.on_cars_dir = on_cars_dir

    @property
    def store(self) -> CarStore:
        if self._store is None:
            raise NeedsSetup()
        return self._store

    @property
    def cars_dir(self) -> str | None:
        return str(self._store.cars_dir) if self._store else None

    def set_cars_dir(self, path: str) -> None:
        if not path or not str(path).strip():
            raise StoreError("elige una carpeta")
        store = CarStore(Path(str(path).strip()).expanduser())
        self._store = store
        if self.on_cars_dir:
            self.on_cars_dir(store.cars_dir)


def make_handler(app: AppState):
    class Handler(BaseHTTPRequestHandler):
        server_version = "ACTuner/1.0"

        def log_message(self, fmt, *args):  # keep the console quiet
            pass

        # -- helpers -------------------------------------------------------
        def _send(self, status: int, body: bytes, ctype: str) -> None:
            self.send_response(status)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(body)

        def _json(self, data, status: int = 200) -> None:
            self._send(status, json.dumps(data).encode(), "application/json")

        def _error(self, message: str, status: int = 400) -> None:
            self._json({"error": message}, status)

        def _body(self) -> dict:
            length = int(self.headers.get("Content-Length") or 0)
            if length > MAX_BODY:
                raise StoreError("la solicitud es demasiado grande")
            data = json.loads(self.rfile.read(length) or b"{}")
            if not isinstance(data, dict):
                raise StoreError("se esperaba un objeto JSON")
            return data

        def _parts(self) -> list[str]:
            return [unquote(p) for p in urlparse(self.path).path.split("/") if p]

        def _dispatch(self, method: str) -> None:
            try:
                self._route(method, self._parts())
            except NeedsSetup:
                self._json({"error": "elige la carpeta de coches de Assetto Corsa", "needs_setup": True}, 409)
            except (StoreError, TuningError, AcdError, json.JSONDecodeError) as exc:
                self._error(str(exc))
            except Exception as exc:  # noqa: BLE001 - report to UI instead of dropping
                self._error(f"error inesperado: {exc}", 500)

        def do_GET(self):
            self._dispatch("GET")

        def do_POST(self):
            self._dispatch("POST")

        def do_PUT(self):
            self._dispatch("PUT")

        def do_DELETE(self):
            self._dispatch("DELETE")

        # -- routes --------------------------------------------------------
        def _route(self, method: str, parts: list[str]) -> None:
            if method == "GET" and (not parts or parts[0] != "api"):
                return self._static(parts)
            if parts == ["api", "config"]:
                if method == "POST":
                    app.set_cars_dir(self._body().get("cars_dir"))
                elif method != "GET":
                    return self._error("no encontrado", 404)
                return self._json({"cars_dir": app.cars_dir})
            if parts[:2] != ["api", "cars"]:
                return self._error("no encontrado", 404)
            store = app.store
            rest = parts[2:]
            if method == "GET" and not rest:
                return self._json({"cars_dir": str(store.cars_dir), "cars": store.list_cars()})
            if not rest:
                return self._error("no encontrado", 404)
            name, action = rest[0], rest[1:]

            if method == "GET" and not action:
                return self._json(car_payload(store, name))
            if method == "GET" and len(action) == 2 and action[0] == "files":
                car = store.load(name)
                if action[1] not in car.files:
                    return self._error("archivo no encontrado", 404)
                return self._json({"name": action[1], "text": car.files[action[1]].decode(ENCODING)})
            if method == "PUT" and len(action) == 2 and action[0] == "files":
                car = store.load(name)
                if action[1] not in car.files:
                    return self._error("archivo no encontrado", 404)
                car.files[action[1]] = str(self._body().get("text", "")).encode(ENCODING)
                store.save(car)
                return self._json(car_payload(store, name))
            if method == "POST" and action == ["tuning"]:
                body = self._body()
                car = store.load(name)
                car.files = apply_tuning(car.files, body.get("tuning") or {})
                store.save(car)
                warning = store.update_ui(name, read_tuning(car.files)) if body.get("update_ui") else None
                return self._json({**car_payload(store, name), "ui_warning": warning})
            if method == "GET" and action == ["badge"]:
                badge = store.car_dir(name) / "ui" / "badge.png"
                if not badge.is_file():
                    return self._error("este coche no tiene logo", 404)
                return self._send(200, badge.read_bytes(), "image/png")
            if action[:1] == ["versions"]:
                return self._versions(store, method, name, action[1:])
            if method == "POST" and action == ["export"]:
                folder = store.export_folder(name)
                return self._json({"folder": str(folder)})
            if method == "POST" and action == ["restore"]:
                if (store.car_dir(name) / "data.acd.bak").is_file():
                    versions.create_version(store, name, "Antes de restaurar «Original del juego»", auto=True)
                store.restore_backup(name)
                return self._json(car_payload(store, name))
            return self._error("no encontrado", 404)

        def _versions_list(self, store, name: str) -> dict:
            return {"versions": versions.list_versions(store, name),
                    "has_original": (store.car_dir(name) / "data.acd.bak").is_file()}

        def _versions(self, store, method: str, name: str, rest: list[str]) -> None:
            if method == "GET" and not rest:
                return self._json(self._versions_list(store, name))
            if method == "POST" and not rest:
                body = self._body()
                label = body.get("name") if isinstance(body.get("name"), str) else ""
                note = body.get("note") if isinstance(body.get("note"), str) else ""
                created = versions.create_version(store, name, label, note)
                return self._json({**self._versions_list(store, name), "created": created})
            if method == "GET" and len(rest) == 1:
                meta, tuning = versions.version_tuning(store, name, rest[0])
                return self._json({"version": meta, "tuning": tuning})
            if method == "POST" and len(rest) == 2 and rest[1] == "restore":
                versions.restore_version(store, name, rest[0])
                return self._json(car_payload(store, name))
            if method == "DELETE" and len(rest) == 1:
                versions.delete_version(store, name, rest[0])
                return self._json(self._versions_list(store, name))
            return self._error("no encontrado", 404)

        def _static(self, parts: list[str]) -> None:
            rel = "/".join(parts) or "index.html"
            target = (WEB_DIR / rel).resolve()
            if WEB_DIR.resolve() not in target.parents or not target.is_file():
                return self._error("no encontrado", 404)
            ctype = mimetypes.guess_type(target.name)[0] or "application/octet-stream"
            if ctype.startswith("text/") or ctype.endswith("javascript"):
                ctype += "; charset=utf-8"
            self._send(200, target.read_bytes(), ctype)

    return Handler


def serve(store: CarStore | None, host: str = "127.0.0.1", port: int = 8765,
          on_cars_dir=None) -> ThreadingHTTPServer:
    """Serve the UI. With ``store=None`` the UI starts by asking for the cars folder."""
    return ThreadingHTTPServer((host, port), make_handler(AppState(store, on_cars_dir)))
