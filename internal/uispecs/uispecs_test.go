package uispecs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"accartuner/internal/ojson"
	"accartuner/internal/tuning"
)

const fixture = "../../tests/fixtures/testcar/ui/ui_car.json"

var perf = tuning.Performance{
	PeakHP: 201.4, PeakNm: 286.2,
	TorqueCurve: [][2]float64{{0, 0}, {3000, 286.2}},
	PowerCurve:  [][2]float64{{0, 0}, {3000, 122.6}},
}

func f(v float64) *float64 { return &v }

func str(v *ojson.Value) string { return ojson.Marshal(v, "") }

func TestKeepsValueStyleAndUntouchedFields(t *testing.T) {
	raw, _ := os.ReadFile(fixture)
	data, err := Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	Update(data, perf, f(1100))
	s := data.Get("specs")
	want := map[string]string{"bhp": "201bhp", "torque": "286Nm", "weight": "1025kg", "pwratio": "5.10kg/hp", "topspeed": "211km/h"}
	for k, v := range want {
		if got := s.Get(k).Str; got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if got := str(data.Get("torqueCurve").Arr[1]); got != `["3000", "286"]` {
		t.Errorf("torqueCurve %s", got)
	}
	if got := str(data.Get("powerCurve").Arr[1]); got != `["3000", "123"]` {
		t.Errorf("powerCurve %s", got)
	}
	if !strings.Contains(data.Get("description").Str, "plenty of fun") {
		t.Error("description lost")
	}
	if data.Obj[0].Key != "name" || data.Obj[1].Key != "brand" {
		t.Error("key order changed")
	}
}

func TestNumericCurvesAndPlaceholders(t *testing.T) {
	data, _ := Load([]byte(`{"specs": {"bhp": "218 bhp", "pwratio": "_kg/hp"}, "torqueCurve": [[0.0, 0.0]]}`))
	Update(data, perf, f(1000))
	if got := data.Get("specs").Get("bhp").Str; got != "201 bhp" {
		t.Errorf("bhp %q", got)
	}
	if got := data.Get("specs").Get("pwratio").Str; got != "4.60kg/hp" {
		t.Errorf("pwratio %q", got)
	}
	if got := str(data.Get("torqueCurve").Arr[1]); got != "[3000, 286]" {
		t.Errorf("curve %s", got)
	}
	if data.Get("powerCurve") != nil {
		t.Error("powerCurve should not be added")
	}
}

func TestTrailingCommasBOMAndGarbage(t *testing.T) {
	data, err := Load([]byte("\xef\xbb\xbf{\"specs\": {\"bhp\": \"1bhp\",},}"))
	if err != nil || data.Get("specs").Get("bhp").Str != "1bhp" {
		t.Fatalf("lenient load failed: %v", err)
	}
	if _, err := Load([]byte("not json")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestMarshalMatchesPythonDumps(t *testing.T) {
	data, _ := Load([]byte("{\"a\": \"x\nyé\", \"b\": [1.0, []], \"c\": {}, \"d\": [\"q\\\"\"]}"))
	want := "{\n  \"a\": \"x\\nyé\",\n  \"b\": [\n    1.0,\n    []\n  ],\n  \"c\": {},\n  \"d\": [\n    \"q\\\"\"\n  ]\n}"
	if got := ojson.Marshal(data, "  "); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestUpdateFileKeepsFirstBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ui_car.json")
	original, _ := os.ReadFile(fixture)
	os.WriteFile(path, original, 0o644)
	p := perf
	p.PeakHP = 300
	if err := UpdateFile(path, p, f(1100)); err != nil {
		t.Fatal(err)
	}
	p.PeakHP = 400
	UpdateFile(path, p, f(1100))
	raw, _ := os.ReadFile(path)
	data, _ := Load(raw)
	if data.Get("specs").Get("bhp").Str != "400bhp" {
		t.Fatal("not updated")
	}
	if backup, _ := os.ReadFile(path + ".bak"); !bytes.Equal(backup, original) {
		t.Fatal("backup is not the original")
	}
}

func TestUnparseableFileIsLeftUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ui_car.json")
	os.WriteFile(path, []byte("{broken"), 0o644)
	if err := UpdateFile(path, perf, f(1100)); err == nil {
		t.Fatal("expected error")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{broken" {
		t.Fatal("file modified")
	}
	if _, err := os.Stat(path + ".bak"); err == nil {
		t.Fatal("backup created")
	}
	if err := UpdateFile(filepath.Join(dir, "missing.json"), perf, nil); err == nil || !strings.Contains(err.Error(), "ui_car.json") {
		t.Fatalf("got %v", err)
	}
}
