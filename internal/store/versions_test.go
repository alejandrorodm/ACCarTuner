package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"accartuner/internal/tuning"
)

func fixedClock(s *Store) {
	at := time.Date(2026, 11, 26, 20, 50, 12, 0, time.UTC)
	s.Now = func() time.Time { return at }
}

func setMass(t *testing.T, s *Store, mass float64) {
	t.Helper()
	car, _ := s.Load("testcar")
	m := tuning.Num(mass)
	out, err := tuning.Apply(car.Files, &tuning.Tuning{Car: tuning.Car{Mass: &m}})
	if err != nil {
		t.Fatal(err)
	}
	car.Files = out
	if err := s.Save(car); err != nil {
		t.Fatal(err)
	}
}

func mass(t *testing.T, s *Store) float64 {
	car, _ := s.Load("testcar")
	m, _ := tuning.Read(car.Files)
	return float64(*m.Car.Mass)
}

func TestCreateAndListVersions(t *testing.T) {
	s, _ := setup(t)
	fixedClock(s)
	v1, err := s.CreateVersion("testcar", "  Stock  ", "nota", false)
	if err != nil {
		t.Fatal(err)
	}
	if v1.ID != "20261126-205012" || v1.Name != "Stock" || v1.Note != "nota" || v1.Created != "2026-11-26T20:50:12Z" {
		t.Fatalf("v1 %+v", v1)
	}
	if v1.Stats == nil || v1.Stats.Nm <= 94 || *v1.Stats.Mass != 1100 { // boost raises torque above the 94 Nm table
		t.Fatalf("stats %+v", v1.Stats)
	}
	v2, _ := s.CreateVersion("testcar", "", "", false)
	v3, _ := s.CreateVersion("testcar", "", "", true)
	if v2.ID != "20261126-205012-2" || v2.Name != "Versión 2" || v3.ID != "20261126-205012-3" || v3.Name != "Versión 3" {
		t.Fatalf("v2 %+v v3 %+v", v2, v3)
	}
	v4, _ := s.CreateVersion("testcar", "", "", false)
	if v4.Name != "Versión 3" { // automatic versions don't count
		t.Fatalf("v4 name %q", v4.Name)
	}
	list, _ := s.ListVersions("testcar")
	var ids []string
	for _, v := range list {
		ids = append(ids, v.ID)
	}
	if strings.Join(ids, ",") != "20261126-205012-4,20261126-205012-3,20261126-205012-2,20261126-205012" {
		t.Fatalf("order %v", ids)
	}
}

func TestVersionValidation(t *testing.T) {
	s, _ := setup(t)
	if _, err := s.CreateVersion("testcar", strings.Repeat("a", 81), "", false); err == nil {
		t.Fatal("long name accepted")
	}
	if _, err := s.CreateVersion("testcar", "", strings.Repeat("a", 1001), false); err == nil {
		t.Fatal("long note accepted")
	}
	for _, id := range []string{"../testcar", "20261126-205012", "x"} {
		if err := s.DeleteVersion("testcar", id); err == nil {
			t.Errorf("%q accepted", id)
		}
		if err := s.RestoreVersion("testcar", id); err == nil {
			t.Errorf("%q restored", id)
		}
	}
	if list, _ := s.ListVersions("testcar"); len(list) != 0 {
		t.Fatal("list should be empty")
	}
}

func TestRestoreVersion(t *testing.T) {
	s, dir := setup(t)
	fixedClock(s)
	ui := filepath.Join(dir, "testcar", "ui", "ui_car.json")
	originalUI, _ := os.ReadFile(ui)
	v, _ := s.CreateVersion("testcar", "Ligero", "", false)

	setMass(t, s, 900)
	os.WriteFile(ui, []byte(`{"name": "changed"}`), 0o644)
	if err := s.RestoreVersion("testcar", v.ID); err != nil {
		t.Fatal(err)
	}
	if got := mass(t, s); got != 1100 {
		t.Fatalf("mass after restore %v", got)
	}
	if b, _ := os.ReadFile(ui); !bytes.Equal(b, originalUI) {
		t.Fatal("ui_car.json not restored")
	}
	if b, _ := os.ReadFile(ui + ".bak"); string(b) != `{"name": "changed"}` {
		t.Fatal("ui backup should hold the state before the first change")
	}
	list, _ := s.ListVersions("testcar")
	if len(list) != 2 || !list[0].Auto || list[0].Name != "Antes de restaurar «Ligero»" || *list[0].Stats.Mass != 900 {
		t.Fatalf("auto version %+v", list[0])
	}
	// the automatic version brings the 900 kg state back
	if err := s.RestoreVersion("testcar", list[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := mass(t, s); got != 900 {
		t.Fatalf("mass %v", got)
	}
	_, tm, err := s.VersionTuning("testcar", v.ID)
	if err != nil || *tm.Car.Mass != 1100 {
		t.Fatalf("version tuning %v", err)
	}
	if err := s.DeleteVersion("testcar", v.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.VersionTuning("testcar", v.ID); err == nil {
		t.Fatal("deleted version still readable")
	}
	if cars, _ := s.List(); len(cars) != 1 {
		t.Fatal("versions folder must not affect the car list")
	}
}
