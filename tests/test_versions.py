import shutil
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path

from actuner import versions
from actuner.store import CarStore, StoreError
from actuner.tuning import apply_tuning, read_tuning

FIXTURES = Path(__file__).parent / "fixtures" / "testcar"
NOW = datetime(2026, 11, 26, 20, 50, 12, tzinfo=timezone.utc)


class VersionsTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        shutil.copytree(FIXTURES, self.tmp / "testcar")
        self.store = CarStore(self.tmp)
        self.ui = self.tmp / "testcar" / "ui" / "ui_car.json"

    def tearDown(self):
        shutil.rmtree(self.tmp)

    def set_mass(self, mass):
        car = self.store.load("testcar")
        car.files = apply_tuning(car.files, {"car": {"mass": mass}})
        self.store.save(car)

    def mass(self):
        return read_tuning(self.store.load("testcar").files)["car"]["mass"]

    def test_create_and_list(self):
        v1 = versions.create_version(self.store, "testcar", "  Stock  ", "nota", now=NOW)
        self.assertEqual((v1["id"], v1["name"], v1["note"], v1["created"]),
                         ("20261126-205012", "Stock", "nota", "2026-11-26T20:50:12Z"))
        self.assertGreater(v1["stats"]["nm"], 94)
        self.assertEqual(v1["stats"]["mass"], 1100)
        v2 = versions.create_version(self.store, "testcar", now=NOW)
        v3 = versions.create_version(self.store, "testcar", auto=True, now=NOW)
        v4 = versions.create_version(self.store, "testcar", now=NOW)
        self.assertEqual((v2["id"], v2["name"]), ("20261126-205012-2", "Versión 2"))
        self.assertEqual((v3["id"], v3["name"]), ("20261126-205012-3", "Versión 3"))
        self.assertEqual(v4["name"], "Versión 3")
        ids = [v["id"] for v in versions.list_versions(self.store, "testcar")]
        self.assertEqual(ids, ["20261126-205012-4", "20261126-205012-3", "20261126-205012-2", "20261126-205012"])

    def test_validation(self):
        with self.assertRaises(StoreError):
            versions.create_version(self.store, "testcar", "a" * 81)
        with self.assertRaises(StoreError):
            versions.create_version(self.store, "testcar", note="a" * 1001)
        for vid in ("../testcar", "20261126-205012", "x"):
            with self.assertRaises(StoreError):
                versions.delete_version(self.store, "testcar", vid)
            with self.assertRaises(StoreError):
                versions.restore_version(self.store, "testcar", vid)
        self.assertEqual(versions.list_versions(self.store, "testcar"), [])

    def test_restore(self):
        original_ui = self.ui.read_bytes()
        v = versions.create_version(self.store, "testcar", "Ligero")
        self.set_mass(900)
        self.ui.write_text('{"name": "changed"}')
        versions.restore_version(self.store, "testcar", v["id"])
        self.assertEqual(self.mass(), 1100)
        self.assertEqual(self.ui.read_bytes(), original_ui)
        self.assertEqual(self.ui.with_name("ui_car.json.bak").read_text(), '{"name": "changed"}')
        latest = versions.list_versions(self.store, "testcar")[0]
        self.assertTrue(latest["auto"])
        self.assertEqual(latest["name"], "Antes de restaurar «Ligero»")
        self.assertEqual(latest["stats"]["mass"], 900)
        versions.restore_version(self.store, "testcar", latest["id"])
        self.assertEqual(self.mass(), 900)
        meta, tuning = versions.version_tuning(self.store, "testcar", v["id"])
        self.assertEqual(tuning["car"]["mass"], 1100)
        versions.delete_version(self.store, "testcar", v["id"])
        with self.assertRaises(StoreError):
            versions.version_tuning(self.store, "testcar", v["id"])
        self.assertEqual(len(self.store.list_cars()), 1)


if __name__ == "__main__":
    unittest.main()


class RestoreOriginalApiTest(unittest.TestCase):
    def test_restore_original_saves_current_state_first(self):
        import json
        import threading
        import urllib.request

        from actuner.server import serve

        tmp = Path(tempfile.mkdtemp())
        try:
            shutil.copytree(FIXTURES, tmp / "testcar")
            httpd = serve(CarStore(tmp), port=0)
            threading.Thread(target=httpd.serve_forever, daemon=True).start()
            base = f"http://127.0.0.1:{httpd.server_address[1]}/api/cars/testcar"

            def post(path, body):
                req = urllib.request.Request(base + path, data=json.dumps(body).encode(), method="POST",
                                             headers={"Content-Type": "application/json"})
                with urllib.request.urlopen(req) as r:
                    return json.loads(r.read())
            try:
                post("/tuning", {"tuning": {"car": {"mass": 900}}})
                car = post("/restore", {})
                self.assertEqual(car["tuning"]["car"]["mass"], 1100)
                with urllib.request.urlopen(base + "/versions") as r:
                    latest = json.loads(r.read())["versions"][0]
                self.assertEqual((latest["name"], latest["auto"], latest["stats"]["mass"]),
                                 ("Antes de restaurar «Original del juego»", True, 900))
            finally:
                httpd.shutdown()
                httpd.server_close()
        finally:
            shutil.rmtree(tmp)
