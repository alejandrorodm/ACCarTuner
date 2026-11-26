package store

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"accartuner/internal/tuning"
)

const fixtures = "../../tests/fixtures/testcar"

func setup(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	car := filepath.Join(dir, "testcar")
	os.MkdirAll(filepath.Join(car, "ui"), 0o755)
	copyTo(t, filepath.Join(fixtures, "data.acd"), filepath.Join(car, "data.acd"))
	copyTo(t, filepath.Join(fixtures, "ui", "ui_car.json"), filepath.Join(car, "ui", "ui_car.json"))
	copyTo(t, filepath.Join(fixtures, "ui", "badge.png"), filepath.Join(car, "ui", "badge.png"))
	os.Mkdir(filepath.Join(dir, "not_a_car"), 0o755)
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s, s.CarsDir
}

func copyTo(t *testing.T, src, dst string) {
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(dst, b, 0o644)
}

func TestListAndRejectTraversal(t *testing.T) {
	s, _ := setup(t)
	cars, _ := s.List()
	if len(cars) != 1 || cars[0].ID != "testcar" || cars[0].Name != "Test Car" || cars[0].Brand != "Testing" || !cars[0].HasBadge {
		t.Fatalf("cars %+v", cars)
	}
	for _, name := range []string{"..", "../x", "missing", "a\\b"} {
		if _, err := s.Load(name); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
	if _, err := New(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing folder accepted")
	}
}

func TestSaveKeepsFirstBackupAndRestore(t *testing.T) {
	s, dir := setup(t)
	original, _ := os.ReadFile(filepath.Join(fixtures, "data.acd"))
	originalUI, _ := os.ReadFile(filepath.Join(fixtures, "ui", "ui_car.json"))
	for _, mass := range []float64{900, 800} {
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
	if b, _ := os.ReadFile(filepath.Join(dir, "testcar", "data.acd.bak")); !bytes.Equal(b, original) {
		t.Fatal("backup is not the original")
	}
	car, _ := s.Load("testcar")
	tm, _ := tuning.Read(car.Files)
	if *tm.Car.Mass != 800 {
		t.Fatalf("mass %v", *tm.Car.Mass)
	}
	if w := s.UpdateUI("testcar", tm); w != "" {
		t.Fatal(w)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "testcar", "ui", "ui_car.json")); bytes.Equal(b, originalUI) {
		t.Fatal("ui not updated")
	}
	if err := s.RestoreBackup("testcar"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "testcar", "data.acd")); !bytes.Equal(b, original) {
		t.Fatal("data.acd not restored")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "testcar", "ui", "ui_car.json")); !bytes.Equal(b, originalUI) {
		t.Fatal("ui_car.json not restored")
	}
}

func TestExportFolderAndFolderSource(t *testing.T) {
	s, dir := setup(t)
	folder, err := s.ExportFolder("testcar")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "engine.ini")); !bytes.HasPrefix(b, []byte("[HEADER]")) {
		t.Fatal("engine.ini not unpacked")
	}
	os.Remove(filepath.Join(dir, "testcar", "data.acd"))
	car, err := s.Load("testcar")
	if err != nil || car.Source != "folder" || len(car.Files.Names) != 7 {
		t.Fatalf("folder load: %v", err)
	}
}

func TestUpdateUIReportsMissingFile(t *testing.T) {
	s, dir := setup(t)
	os.Remove(filepath.Join(dir, "testcar", "ui", "ui_car.json"))
	car, _ := s.Load("testcar")
	tm, _ := tuning.Read(car.Files)
	if w := s.UpdateUI("testcar", tm); !strings.Contains(w, "ui_car.json") {
		t.Fatalf("warning %q", w)
	}
}

func TestSteamLibraries(t *testing.T) {
	root := t.TempDir()
	steam := filepath.Join(root, "Steam")
	other := filepath.Join(root, "Games", "SteamLibrary")
	cars := filepath.Join(other, "steamapps", "common", "assettocorsa", "content", "cars")
	os.MkdirAll(cars, 0o755)
	os.MkdirAll(filepath.Join(steam, "steamapps"), 0o755)
	esc := func(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }
	vdf := "\"libraryfolders\"\n{\n\t\"0\"\n\t{\n\t\t\"path\"\t\t\"" + esc(steam) + "\"\n\t}\n\t\"1\"\n\t{\n\t\t\"path\"\t\t\"" + esc(other) + "\"\n\t}\n}\n"
	os.WriteFile(filepath.Join(steam, "steamapps", "libraryfolders.vdf"), []byte(vdf), 0o644)
	if got := SteamLibraryCarsDirs([]string{steam}); !reflect.DeepEqual(got, []string{cars}) {
		t.Fatalf("got %v", got)
	}
	if got := SteamLibraryCarsDirs([]string{filepath.Join(root, "nope")}); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestBrandFallbackAndBadgePath(t *testing.T) {
	s, dir := setup(t)
	if p, err := s.BadgePath("testcar"); err != nil || filepath.Base(p) != "badge.png" {
		t.Fatalf("badge %q %v", p, err)
	}
	os.Remove(filepath.Join(dir, "testcar", "ui", "badge.png"))
	if _, err := s.BadgePath("testcar"); err == nil {
		t.Fatal("missing badge accepted")
	}
	// broken JSON still yields name and brand through the regex fallback
	os.WriteFile(filepath.Join(dir, "testcar", "ui", "ui_car.json"), []byte(`{"name": "Roto", "brand": " Marca ", [`), 0o644)
	cars, _ := s.List()
	if cars[0].Name != "Roto" || cars[0].Brand != "Marca" || cars[0].HasBadge {
		t.Fatalf("fallback %+v", cars[0])
	}
}
