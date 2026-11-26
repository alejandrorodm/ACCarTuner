"""Command line entry point: ``python -m actuner [--cars PATH]``."""
from __future__ import annotations

import argparse
import sys
import webbrowser
from pathlib import Path

from .server import serve
from .store import CarStore, StoreError, default_cars_dirs


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        prog="actuner",
        description="Unpack Assetto Corsa data.acd files and tune car physics in your browser.",
    )
    parser.add_argument("--cars", type=Path, help="path to assettocorsa/content/cars")
    parser.add_argument("--port", type=int, default=8765)
    parser.add_argument("--no-browser", action="store_true", help="do not open a browser tab")
    args = parser.parse_args(argv)

    cars_dir = args.cars or next(iter(default_cars_dirs()), None)
    if cars_dir is None:
        parser.error("Assetto Corsa not found automatically; pass --cars <content/cars folder>")
    try:
        store = CarStore(cars_dir)
    except StoreError as exc:
        parser.error(str(exc))

    httpd = serve(store, port=args.port)
    url = f"http://127.0.0.1:{httpd.server_address[1]}/"
    print(f"Cars folder: {store.cars_dir}\nOpen {url}  (Ctrl+C to stop)")
    if not args.no_browser:
        webbrowser.open(url)
    try:
        httpd.serve_forever()
    except KeyboardInterrupt:
        pass
    return 0


if __name__ == "__main__":
    sys.exit(main())
