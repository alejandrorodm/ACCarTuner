import json
import shutil
import tempfile
import unittest
from pathlib import Path

from actuner.acd import read_acd
from actuner.store import CarStore
from actuner.tuning import apply_tuning, performance, read_tuning
from actuner.ui_specs import UiSpecsError, load_ui, update_specs, update_ui_file

FIXTURES = Path(__file__).parent / "fixtures" / "testcar"


class PerformanceTest(unittest.TestCase):
    def test_boost_adds_to_peak(self):
        t = read_tuning(read_acd(FIXTURES / "data.acd")[0])
        perf = performance(t)
        no_turbo = performance({**t, "engine": {**t["engine"], "turbos": []}})
        self.assertGreater(perf["peak_hp"], no_turbo["peak_hp"])
        self.assertEqual(no_turbo["peak_nm"], 94)
        self.assertTrue(all(r <= t["engine"]["limiter"] for r, _ in perf["torque_curve"]))


class UpdateSpecsTest(unittest.TestCase):
    PERF = {"peak_hp": 201.4, "peak_nm": 286.2, "torque_curve": [[0, 0], [3000, 286.2]], "power_curve": [[0, 0], [3000, 122.6]]}

    def test_keeps_value_style_and_untouched_fields(self):
        data = load_ui((FIXTURES / "ui" / "ui_car.json").read_bytes())
        update_specs(data, self.PERF, mass=1100)
        s = data["specs"]
        self.assertEqual(s["bhp"], "201bhp")
        self.assertEqual(s["torque"], "286Nm")
        self.assertEqual(s["weight"], "1025kg")
        self.assertEqual(s["pwratio"], "5.10kg/hp")
        self.assertEqual(s["topspeed"], "211km/h")
        self.assertEqual(data["torqueCurve"][1], ["3000", "286"])
        self.assertEqual(data["powerCurve"][1], ["3000", "123"])
        self.assertIn("plenty of fun", data["description"])

    def test_numeric_curves_and_placeholders(self):
        data = {"specs": {"bhp": "218 bhp", "pwratio": "_kg/hp"}, "torqueCurve": [[0.0, 0.0]]}
        update_specs(data, self.PERF, mass=1000)
        self.assertEqual(data["specs"]["bhp"], "201 bhp")
        self.assertEqual(data["specs"]["pwratio"], "4.60kg/hp")
        self.assertEqual(data["torqueCurve"][1], [3000, 286])
        self.assertNotIn("powerCurve", data)

    def test_trailing_commas_and_bom(self):
        data = load_ui(b'\xef\xbb\xbf{"specs": {"bhp": "1bhp",},}')
        self.assertEqual(data["specs"]["bhp"], "1bhp")

    def test_garbage_raises(self):
        with self.assertRaises(UiSpecsError):
            load_ui(b"not json")


class UiFileTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        shutil.copytree(FIXTURES, self.tmp / "testcar")
        self.store = CarStore(self.tmp)
        self.ui = self.tmp / "testcar" / "ui" / "ui_car.json"

    def tearDown(self):
        shutil.rmtree(self.tmp)

    def test_update_writes_and_keeps_first_backup(self):
        original = self.ui.read_bytes()
        update_ui_file(self.ui, {**UpdateSpecsTest.PERF, "peak_hp": 300}, 1100)
        update_ui_file(self.ui, {**UpdateSpecsTest.PERF, "peak_hp": 400}, 1100)
        self.assertEqual(json.loads(self.ui.read_text("utf-8"))["specs"]["bhp"], "400bhp")
        self.assertEqual((self.ui.parent / "ui_car.json.bak").read_bytes(), original)

    def test_unparseable_file_is_left_untouched(self):
        self.ui.write_bytes(b"{broken")
        with self.assertRaises(UiSpecsError):
            update_ui_file(self.ui, UpdateSpecsTest.PERF, 1100)
        self.assertEqual(self.ui.read_bytes(), b"{broken")
        self.assertFalse((self.ui.parent / "ui_car.json.bak").exists())

    def test_store_save_with_ui_and_restore(self):
        original = self.ui.read_bytes()
        car = self.store.load("testcar")
        t = read_tuning(car.files)
        t["engine"]["power_curve"] = [[r, n * 2] for r, n in t["engine"]["power_curve"]]
        car.files = apply_tuning(car.files, t)
        self.store.save(car)
        warning = self.store.update_ui("testcar", t)
        self.assertIsNone(warning)
        bhp = int(json.loads(self.ui.read_text("utf-8"))["specs"]["bhp"].rstrip("bhp"))
        self.assertEqual(bhp, round(performance(t)["peak_hp"]))
        self.store.restore_backup("testcar")
        self.assertEqual(self.ui.read_bytes(), original)

    def test_store_reports_missing_ui(self):
        self.ui.unlink()
        t = read_tuning(self.store.load("testcar").files)
        self.assertIn("ui_car.json", self.store.update_ui("testcar", t))


if __name__ == "__main__":
    unittest.main()
