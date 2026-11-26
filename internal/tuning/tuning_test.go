package tuning

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"accartuner/internal/acd"
)

func load(t *testing.T) *acd.Files {
	t.Helper()
	files, _, err := acd.Read("../../tests/fixtures/testcar/data.acd")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func n(v float64) *Num { x := Num(v); return &x }

func floats(ns []*Num) []float64 {
	out := []float64{}
	for _, v := range ns {
		out = append(out, float64(*v))
	}
	return out
}

func TestReadModel(t *testing.T) {
	m, err := Read(load(t))
	if err != nil {
		t.Fatal(err)
	}
	if *m.Engine.Limiter != 6500 || *m.Drivetrain.Traction != "FWD" || *m.Car.Mass != 1100 {
		t.Fatalf("unexpected model: %+v", m)
	}
	if got := floats(m.Drivetrain.Gears); !reflect.DeepEqual(got, []float64{3.909, 2.238, 1.52, 1.156, 0.872}) {
		t.Fatalf("gears %v", got)
	}
	if *m.Drivetrain.Final != 3.353 || len(m.Engine.Turbos) != 1 || *m.Engine.Turbos[0].MaxBoost != 1.38 {
		t.Fatal("final or turbo mismatch")
	}
	if m.Car.ScreenName != "Test Car SS" {
		t.Fatalf("screen name %q", m.Car.ScreenName)
	}
}

func TestUTF8AndLatin1ScreenName(t *testing.T) {
	files := load(t).Clone()
	carIni, _ := files.Get("car.ini")
	files.Set("car.ini", []byte(strings.Replace(string(carIni), "Test Car SS", "Citroën Saxo", 1)))
	if m, _ := Read(files); m.Car.ScreenName != "Citroën Saxo" {
		t.Fatalf("utf-8: %q", m.Car.ScreenName)
	}
	files.Set("car.ini", []byte(strings.Replace(string(carIni), "Test Car SS", "Citro\xebn Saxo", 1)))
	if m, _ := Read(files); m.Car.ScreenName != "Citroën Saxo" {
		t.Fatalf("latin-1: %q", m.Car.ScreenName)
	}
}

func TestUnchangedModelChangesNothing(t *testing.T) {
	files := load(t)
	m, _ := Read(files)
	// Go through JSON like the UI does.
	b, _ := json.Marshal(m)
	var back Tuning
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	out, err := Apply(files, &back)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Equal(files) {
		t.Fatal("unchanged model modified files")
	}
}

func TestApplyChanges(t *testing.T) {
	files := load(t)
	m, _ := Read(files)
	m.Engine.Limiter = n(7200)
	m.Engine.Turbos[0].MaxBoost = n(1.6)
	for _, p := range m.Engine.PowerCurve {
		p[1] = n(float64(*p[1]) * 1.2)
	}
	m.Drivetrain.Gears = []*Num{n(3.5), n(2.4), n(1.8), n(1.4), n(1.1), n(0.9)}
	rwd := "rwd"
	m.Drivetrain.Traction = &rwd
	m.Car.Mass = n(950)
	out, err := Apply(files, m)
	if err != nil {
		t.Fatal(err)
	}
	back, _ := Read(out)
	if *back.Engine.Limiter != 7200 || *back.Engine.Turbos[0].MaxBoost != 1.6 || *back.Car.Mass != 950 || *back.Drivetrain.Traction != "RWD" {
		t.Fatal("values not applied")
	}
	if got := float64(*back.Engine.PowerCurve[15][1]); got < 112.79 || got > 112.81 {
		t.Fatalf("curve point %v", got)
	}
	if got := floats(back.Drivetrain.Gears); !reflect.DeepEqual(got, []float64{3.5, 2.4, 1.8, 1.4, 1.1, 0.9}) {
		t.Fatalf("gears %v", got)
	}
	drive, _ := out.Get("drivetrain.ini")
	order := regexp.MustCompile(`(GEAR_\w+|FINAL)=`).FindAllStringSubmatch(string(drive), -1)
	var keys []string
	for _, o := range order {
		keys = append(keys, o[1])
	}
	if strings.Join(keys, ",") != "GEAR_R,GEAR_1,GEAR_2,GEAR_3,GEAR_4,GEAR_5,GEAR_6,FINAL" {
		t.Fatalf("gear order %v", keys)
	}
	carIni, _ := out.Get("car.ini")
	if !strings.Contains(string(carIni), "; total vehicle mass in kg") {
		t.Fatal("comment lost")
	}
	a, _ := out.Get("aero.ini")
	b, _ := files.Get("aero.ini")
	if string(a) != string(b) {
		t.Fatal("untouched file changed")
	}
}

func TestFewerGearsRemovesExtraLines(t *testing.T) {
	files := load(t)
	m, _ := Read(files)
	m.Drivetrain.Gears = []*Num{n(3), n(2), n(1), n(0.8)}
	out, err := Apply(files, m)
	if err != nil {
		t.Fatal(err)
	}
	drive, _ := out.Get("drivetrain.ini")
	if strings.Contains(string(drive), "GEAR_5") {
		t.Fatal("GEAR_5 not removed")
	}
	back, _ := Read(out)
	if got := floats(back.Drivetrain.Gears); !reflect.DeepEqual(got, []float64{3, 2, 1, 0.8}) {
		t.Fatalf("gears %v", got)
	}
}

func TestValidation(t *testing.T) {
	files := load(t)
	bad := []string{
		`{"engine": {"limiter": 500, "minimum": 900}}`,
		`{"engine": {"power_curve": [[0, 1], [0, 2]]}}`,
		`{"drivetrain": {"gears": []}}`,
		`{"drivetrain": {"gears": [1.0, -2]}}`,
		`{"drivetrain": {"traction": "4WD"}}`,
		`{"car": {"mass": "abc"}}`,
	}
	for _, js := range bad {
		var m Tuning
		err := json.Unmarshal([]byte(js), &m)
		if err == nil {
			_, err = Apply(files, &m)
		}
		if err == nil {
			t.Errorf("%s: expected an error", js)
		}
	}
	var m Tuning
	json.Unmarshal([]byte(`{"drivetrain": {"traction": "X"}}`), &m)
	if _, err := Apply(files, &m); err == nil || !strings.Contains(err.Error(), "tracción") {
		t.Fatalf("got %v", err)
	}
}

func TestBoostAddsToPeak(t *testing.T) {
	m, _ := Read(load(t))
	withTurbo := Compute(m)
	m.Engine.Turbos = nil
	plain := Compute(m)
	if withTurbo.PeakHP <= plain.PeakHP || plain.PeakNm != 94 {
		t.Fatalf("turbo %v plain %v", withTurbo.PeakHP, plain)
	}
	for _, p := range withTurbo.TorqueCurve {
		if p[0] > 6500 {
			t.Fatal("point beyond limiter")
		}
	}
}
