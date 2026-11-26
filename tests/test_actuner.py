import json
import shutil
import tempfile
import threading
import unittest
import urllib.request
from pathlib import Path

from actuner.acd import AcdError, pack, read_acd, unpack
from actuner.ini import IniDoc
from actuner.lut import format_lut, parse_lut
from actuner.server import serve
from actuner.store import CarStore, StoreError
from actuner.tuning import TuningError, apply_tuning, read_tuning

FIXTURE = Path(__file__).parent / "fixtures" / "testcar" / "data.acd"


class AcdTest(unittest.TestCase):
    def test_decrypts_real_archive(self):
        files, header = read_acd(FIXTURE)
        self.assertEqual(header, b"")
        self.assertIn("engine.ini", files)
        self.assertTrue(files["engine.ini"].startswith(b"[HEADER]"))
        self.assertTrue(files["power.lut"].decode().strip().endswith("7750|0"))

    def test_repack_is_byte_identical(self):
        files, header = read_acd(FIXTURE)
        self.assertEqual(pack(files, "testcar", header), FIXTURE.read_bytes())

    def test_real_archive_roundtrip(self):
        real = Path(__file__).parent / "fixtures" / "real" / "abarth500" / "data.acd"
        if not real.is_file():
            self.skipTest("no local game archive in tests/fixtures/real")
        files, header = read_acd(real)
        self.assertTrue(files["engine.ini"].startswith(b"[HEADER]"))
        self.assertEqual(pack(files, "abarth500", header), real.read_bytes())

    def test_roundtrip_with_v2_header(self):
        header = (-1111).to_bytes(4, "little", signed=True) + b"\x01\x00\x00\x00"
        files = {"a.ini": b"[X]\nA=1\n", "b.lut": bytes(range(256))}
        raw = pack(files, "Some_Car", header)
        self.assertEqual(unpack(raw, "some_car"), (files, header))

    def test_corrupt_archive_raises(self):
        with self.assertRaises(AcdError):
            unpack(b"\xff\xff\x00\x00abc", "car")


class IniTest(unittest.TestCase):
    TEXT = "[A]\nX=1\t\t; comment\nY=2\n\n[B]\nZ=3\n"

    def test_set_keeps_comment_and_untouched_lines(self):
        doc = IniDoc(self.TEXT)
        doc.set("a", "x", 5)
        self.assertEqual(str(doc), "[A]\nX=5\t\t; comment\nY=2\n\n[B]\nZ=3\n")

    def test_set_adds_missing_key_and_section(self):
        doc = IniDoc(self.TEXT)
        doc.set("A", "W", 1.5)
        doc.set("C", "Q", "RWD")
        self.assertEqual(doc.get("A", "W"), "1.5")
        self.assertEqual(doc.to_dict()["C"], {"Q": "RWD"})

    def test_set_after_anchor(self):
        doc = IniDoc(self.TEXT)
        doc.set("A", "N", 7, after="X")
        self.assertEqual(str(doc), "[A]\nX=1\t\t; comment\nN=7\nY=2\n\n[B]\nZ=3\n")

    def test_remove(self):
        doc = IniDoc(self.TEXT)
        doc.remove("A", "Y")
        self.assertIsNone(doc.get("A", "Y"))
        self.assertEqual(doc.get("A", "X"), "1")

    def test_lut_roundtrip(self):
        pts = parse_lut("0|10\n; c\n1000|20.5 ; x\n")
        self.assertEqual(pts, [(0, 10), (1000, 20.5)])
        self.assertEqual(format_lut(pts), "0|10\n1000|20.5\n")


class TuningTest(unittest.TestCase):
    def setUp(self):
        self.files, _ = read_acd(FIXTURE)

    def test_read_model(self):
        t = read_tuning(self.files)
        self.assertEqual(t["engine"]["limiter"], 6500)
        self.assertEqual(t["drivetrain"]["traction"], "FWD")
        self.assertEqual(t["drivetrain"]["gears"], [3.909, 2.238, 1.52, 1.156, 0.872])
        self.assertEqual(t["drivetrain"]["final"], 3.353)
        self.assertEqual(t["car"]["mass"], 1100)
        self.assertEqual(len(t["engine"]["turbos"]), 1)
        self.assertEqual(t["engine"]["turbos"][0]["max_boost"], 1.38)

    def test_utf8_screen_name(self):
        files = dict(self.files)
        files["car.ini"] = files["car.ini"].replace(b"Test Car SS", "Citroën Saxo".encode("utf-8"))
        self.assertEqual(read_tuning(files)["car"]["screen_name"], "Citroën Saxo")
        files["car.ini"] = files["car.ini"].replace("Citroën".encode("utf-8"), "Citroën".encode("latin-1"))
        self.assertEqual(read_tuning(files)["car"]["screen_name"], "Citroën Saxo")

    def test_unchanged_model_changes_nothing(self):
        out = apply_tuning(self.files, read_tuning(self.files))
        self.assertEqual(out, self.files)

    def test_apply_changes(self):
        t = read_tuning(self.files)
        t["engine"]["limiter"] = 7200
        t["engine"]["turbos"][0]["max_boost"] = 1.6
        t["engine"]["power_curve"] = [[r, n * 1.2] for r, n in t["engine"]["power_curve"]]
        t["drivetrain"]["gears"] = [3.5, 2.4, 1.8, 1.4, 1.1, 0.9]
        t["drivetrain"]["traction"] = "rwd"
        t["car"]["mass"] = 950
        out = apply_tuning(self.files, t)
        back = read_tuning(out)
        self.assertEqual(back["engine"]["limiter"], 7200)
        self.assertEqual(back["engine"]["turbos"][0]["max_boost"], 1.6)
        self.assertAlmostEqual(back["engine"]["power_curve"][15][1], 94 * 1.2)
        self.assertEqual(back["drivetrain"]["gears"], [3.5, 2.4, 1.8, 1.4, 1.1, 0.9])
        self.assertEqual(back["drivetrain"]["traction"], "RWD")
        gears_block = out["drivetrain.ini"].decode()
        self.assertLess(gears_block.index("GEAR_5"), gears_block.index("GEAR_6=0.9"))
        self.assertLess(gears_block.index("GEAR_6=0.9"), gears_block.index("FINAL"))
        self.assertEqual(back["car"]["mass"], 950)
        # comments on edited lines survive
        self.assertIn("; total vehicle mass in kg", out["car.ini"].decode())
        # untouched files are identical
        self.assertEqual(out["aero.ini"], self.files["aero.ini"])

    def test_fewer_gears_removes_extra_lines(self):
        t = read_tuning(self.files)
        t["drivetrain"]["gears"] = [3.0, 2.0, 1.0, 0.8]
        out = apply_tuning(self.files, t)
        text = out["drivetrain.ini"].decode()
        self.assertNotIn("GEAR_5", text)
        self.assertEqual(read_tuning(out)["drivetrain"]["gears"], [3.0, 2.0, 1.0, 0.8])

    def test_validation(self):
        bad = [
            {"engine": {"limiter": 500, "minimum": 900}},
            {"engine": {"power_curve": [[0, 1], [0, 2]]}},
            {"drivetrain": {"gears": []}},
            {"drivetrain": {"gears": [1.0, -2]}},
            {"drivetrain": {"traction": "4WD"}},
            {"car": {"mass": "abc"}},
        ]
        for tuning in bad:
            with self.subTest(tuning=tuning), self.assertRaises(TuningError):
                apply_tuning(self.files, tuning)


class StoreAndServerTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        (self.tmp / "testcar").mkdir()
        shutil.copy(FIXTURE, self.tmp / "testcar" / "data.acd")
        (self.tmp / "not_a_car").mkdir()
        self.store = CarStore(self.tmp)

    def tearDown(self):
        shutil.rmtree(self.tmp)

    def test_list_and_reject_traversal(self):
        self.assertEqual([c["id"] for c in self.store.list_cars()], ["testcar"])
        for name in ("..", "../x", "missing"):
            with self.assertRaises(StoreError):
                self.store.load(name)

    def test_save_keeps_first_backup(self):
        car = self.store.load("testcar")
        car.files = apply_tuning(car.files, {"car": {"mass": 900}})
        self.store.save(car)
        car.files = apply_tuning(car.files, {"car": {"mass": 800}})
        self.store.save(car)
        backup = self.tmp / "testcar" / "data.acd.bak"
        self.assertEqual(backup.read_bytes(), FIXTURE.read_bytes())
        self.assertEqual(read_tuning(self.store.load("testcar").files)["car"]["mass"], 800)
        self.store.restore_backup("testcar")
        self.assertEqual((self.tmp / "testcar" / "data.acd").read_bytes(), FIXTURE.read_bytes())

    def test_export_folder(self):
        folder = self.store.export_folder("testcar")
        self.assertTrue((folder / "engine.ini").read_bytes().startswith(b"[HEADER]"))

    def test_http_api(self):
        httpd = serve(self.store, port=0)
        threading.Thread(target=httpd.serve_forever, daemon=True).start()
        base = f"http://127.0.0.1:{httpd.server_address[1]}"

        def call(path, data=None, method=None):
            req = urllib.request.Request(base + path, method=method,
                                         data=json.dumps(data).encode() if data is not None else None,
                                         headers={"Content-Type": "application/json"})
            try:
                with urllib.request.urlopen(req) as r:
                    return r.status, json.loads(r.read())
            except urllib.error.HTTPError as e:
                return e.code, json.loads(e.read())

        try:
            status, cars = call("/api/cars")
            self.assertEqual(cars["cars"][0]["id"], "testcar")
            status, car = call("/api/cars/testcar")
            self.assertEqual(car["tuning"]["engine"]["limiter"], 6500)
            status, car = call("/api/cars/testcar/tuning", {"tuning": {"engine": {"limiter": 7000}}}, "POST")
            self.assertEqual((status, car["tuning"]["engine"]["limiter"], car["has_backup"]), (200, 7000, True))
            ui = self.tmp / "testcar" / "ui" / "ui_car.json"
            ui.parent.mkdir()
            ui.write_text('{"specs": {"bhp": "160bhp"}}')
            call("/api/cars/testcar/tuning", {"tuning": {"engine": {"limiter": 7100}}}, "POST")
            self.assertEqual(ui.read_text(), '{"specs": {"bhp": "160bhp"}}')
            status, car = call("/api/cars/testcar/tuning",
                               {"tuning": {"engine": {"limiter": 7000}}, "update_ui": True}, "POST")
            self.assertEqual((status, car["ui_warning"]), (200, None))
            self.assertEqual(car["ui_specs"]["bhp"], json.loads(ui.read_text())["specs"]["bhp"])
            self.assertNotEqual(car["ui_specs"]["bhp"], "160bhp")
            status, err = call("/api/cars/testcar/tuning", {"tuning": {"drivetrain": {"traction": "X"}}}, "POST")
            self.assertEqual(status, 400)
            self.assertIn("tracción", err["error"])
            status, f = call("/api/cars/testcar/files/ai.ini")
            status, car = call("/api/cars/testcar/files/ai.ini", {"text": f["text"] + "\n; edited\n"}, "PUT")
            self.assertEqual(status, 200)
            self.assertTrue(call("/api/cars/testcar/files/ai.ini")[1]["text"].endswith("; edited\n"))
            self.assertEqual(call("/api/cars/..%2F..%2Fetc")[0], 400)
            with urllib.request.urlopen(base + "/") as r:
                self.assertIn(b"<html", r.read())
        finally:
            httpd.shutdown()
            httpd.server_close()


if __name__ == "__main__":
    unittest.main()
