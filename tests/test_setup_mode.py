import json
import shutil
import tempfile
import threading
import unittest
import urllib.error
import urllib.request
from pathlib import Path

from actuner.server import serve
from actuner.store import steam_library_cars_dirs

FIXTURE = Path(__file__).parent / "fixtures" / "testcar" / "data.acd"


class SteamLibrariesTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())

    def tearDown(self):
        shutil.rmtree(self.tmp)

    def test_finds_cars_in_secondary_library(self):
        steam = self.tmp / "Steam"
        other = self.tmp / "Games" / "SteamLibrary"
        cars = other / "steamapps" / "common" / "assettocorsa" / "content" / "cars"
        cars.mkdir(parents=True)
        (steam / "steamapps").mkdir(parents=True)
        vdf = '"libraryfolders"\n{\n\t"0"\n\t{\n\t\t"path"\t\t"%s"\n\t}\n\t"1"\n\t{\n\t\t"path"\t\t"%s"\n\t}\n}\n'
        lib = str(other).replace("\\", "\\\\")
        (steam / "steamapps" / "libraryfolders.vdf").write_text(vdf % (str(steam).replace("\\", "\\\\"), lib))
        self.assertEqual(steam_library_cars_dirs([steam]), [cars])

    def test_missing_steam_is_empty(self):
        self.assertEqual(steam_library_cars_dirs([self.tmp / "nope"]), [])


class SetupModeApiTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        (self.tmp / "testcar").mkdir()
        shutil.copy(FIXTURE, self.tmp / "testcar" / "data.acd")
        self.changes = []
        self.httpd = serve(None, port=0, on_cars_dir=self.changes.append)
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()
        self.base = f"http://127.0.0.1:{self.httpd.server_address[1]}"

    def tearDown(self):
        self.httpd.shutdown()
        self.httpd.server_close()
        shutil.rmtree(self.tmp)

    def call(self, path, data=None, method=None):
        req = urllib.request.Request(self.base + path, method=method,
                                     data=json.dumps(data).encode() if data is not None else None,
                                     headers={"Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(req) as r:
                return r.status, json.loads(r.read())
        except urllib.error.HTTPError as e:
            with e:
                return e.code, json.loads(e.read())

    def test_setup_flow(self):
        self.assertEqual(self.call("/api/config"), (200, {"cars_dir": None}))
        status, err = self.call("/api/cars")
        self.assertEqual((status, err.get("needs_setup")), (409, True))
        status, err = self.call("/api/config", {"cars_dir": str(self.tmp / "missing")}, "POST")
        self.assertEqual(status, 400)
        self.assertEqual(self.changes, [])
        status, cfg = self.call("/api/config", {"cars_dir": str(self.tmp)}, "POST")
        self.assertEqual((status, cfg["cars_dir"]), (200, str(self.tmp.resolve())))
        self.assertEqual(self.changes, [self.tmp.resolve()])
        car = self.call("/api/cars")[1]["cars"][0]
        self.assertEqual((car["id"], car["brand"], car["has_badge"]), ("testcar", "", False))
        badge = FIXTURE.parent / "ui" / "badge.png"
        (self.tmp / "testcar" / "ui").mkdir()
        shutil.copy(badge, self.tmp / "testcar" / "ui" / "badge.png")
        shutil.copy(FIXTURE.parent / "ui" / "ui_car.json", self.tmp / "testcar" / "ui" / "ui_car.json")
        car = self.call("/api/cars")[1]["cars"][0]
        self.assertEqual((car["brand"], car["has_badge"]), ("Testing", True))
        with urllib.request.urlopen(self.base + "/api/cars/testcar/badge") as r:
            self.assertEqual((r.headers["Content-Type"], r.read()), ("image/png", badge.read_bytes()))


if __name__ == "__main__":
    unittest.main()
