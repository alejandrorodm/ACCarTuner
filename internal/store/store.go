// Package store gives filesystem access to Assetto Corsa car folders.
package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"accartuner/internal/acd"
	"accartuner/internal/tuning"
	"accartuner/internal/uispecs"
)

// BackupSuffix names the one-time backup of the original archive.
const BackupSuffix = ".bak"

// Error is a user-facing store problem.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errf(format string, a ...any) error { return &Error{fmt.Sprintf(format, a...)} }

var safeName = regexp.MustCompile(`^[^/\\\x00]+$`)

// CarData is a loaded car: where it came from and its files.
type CarData struct {
	Name   string
	Source string // "acd" or "folder"
	Files  *acd.Files
	Header []byte
}

// CarInfo is one entry of the garage list.
type CarInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	HasBackup bool   `json:"has_backup"`
	Brand     string `json:"brand"`
	HasBadge  bool   `json:"has_badge"`
}

// Store reads and writes cars under one content/cars folder.
type Store struct {
	CarsDir string
	Now     func() time.Time // clock for version ids; nil means time.Now
}

// New opens a cars folder.
func New(dir string) (*Store, error) {
	abs, err := filepath.Abs(dir)
	if err == nil {
		if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil {
			abs = resolved
		}
	}
	if err != nil || !isDir(abs) {
		return nil, errf("no se encuentra la carpeta de coches: %s", abs)
	}
	return &Store{CarsDir: abs}, nil
}

func isDir(p string) bool  { i, err := os.Stat(p); return err == nil && i.IsDir() }
func isFile(p string) bool { i, err := os.Stat(p); return err == nil && i.Mode().IsRegular() }

// CarDir validates a car name and returns its folder.
func (s *Store) CarDir(name string) (string, error) {
	if !safeName.MatchString(name) || name == "." || name == ".." {
		return "", errf("nombre de coche no válido: '%s'", name)
	}
	path := filepath.Join(s.CarsDir, name)
	if filepath.Dir(path) != s.CarsDir || !isDir(path) {
		return "", errf("coche no encontrado: %s", name)
	}
	return path, nil
}

func safeFile(name string) error {
	if !safeName.MatchString(name) || name == "." || name == ".." {
		return errf("nombre de archivo no válido: '%s'", name)
	}
	return nil
}

// List returns every car folder that has data.acd or a data folder.
func (s *Store) List() ([]CarInfo, error) {
	entries, err := os.ReadDir(s.CarsDir)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	cars := []CarInfo{}
	for _, e := range entries {
		dir := filepath.Join(s.CarsDir, e.Name())
		if !isDir(dir) {
			continue
		}
		hasACD, hasFolder := isFile(filepath.Join(dir, "data.acd")), isDir(filepath.Join(dir, "data"))
		if !hasACD && !hasFolder {
			continue
		}
		name, brand := uiInfo(dir)
		if name == "" {
			name = e.Name()
		}
		source := "folder"
		if hasACD {
			source = "acd"
		}
		cars = append(cars, CarInfo{
			ID: e.Name(), Name: name, Source: source,
			HasBackup: isFile(filepath.Join(dir, "data.acd"+BackupSuffix)),
			Brand:     brand,
			HasBadge:  isFile(filepath.Join(dir, "ui", "badge.png")),
		})
	}
	return cars, nil
}

var (
	uiNameRe  = regexp.MustCompile(`"name"\s*:\s*"([^"]*)"`)
	uiBrandRe = regexp.MustCompile(`"brand"\s*:\s*"([^"]*)"`)
)

// uiInfo reads the display name and brand from ui/ui_car.json.
func uiInfo(carDir string) (name, brand string) {
	raw, err := os.ReadFile(filepath.Join(carDir, "ui", "ui_car.json"))
	if err != nil {
		return "", ""
	}
	if data, err := uispecs.Load(raw); err == nil {
		if n := data.Get("name"); n != nil {
			name = n.Str
		}
		if b := data.Get("brand"); b != nil {
			brand = strings.TrimSpace(b.Str)
		}
		return name, brand
	}
	text := uispecs.DecodeText(raw)
	if m := uiNameRe.FindStringSubmatch(text); m != nil {
		name = m[1]
	}
	if m := uiBrandRe.FindStringSubmatch(text); m != nil {
		brand = strings.TrimSpace(m[1])
	}
	return name, brand
}

// BadgePath returns the car's brand badge (ui/badge.png).
func (s *Store) BadgePath(name string) (string, error) {
	dir, err := s.CarDir(name)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "ui", "badge.png")
	if !isFile(path) {
		return "", errf("este coche no tiene logo")
	}
	return path, nil
}

// Load reads a car from data.acd, or from its data folder if there is no archive.
func (s *Store) Load(name string) (*CarData, error) {
	dir, err := s.CarDir(name)
	if err != nil {
		return nil, err
	}
	if archive := filepath.Join(dir, "data.acd"); isFile(archive) {
		files, header, err := acd.Read(archive)
		if err != nil {
			return nil, err
		}
		return &CarData{name, "acd", files, header}, nil
	}
	folder := filepath.Join(dir, "data")
	if !isDir(folder) {
		return nil, errf("%s no tiene data.acd ni carpeta data", name)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	files := acd.NewFiles()
	for _, e := range entries { // ReadDir is sorted by name
		if p := filepath.Join(folder, e.Name()); isFile(p) {
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			files.Set(e.Name(), b)
		}
	}
	return &CarData{name, "folder", files, nil}, nil
}

// Save writes a car back where it came from, keeping one backup of the
// original archive.
func (s *Store) Save(car *CarData) error {
	dir, err := s.CarDir(car.Name)
	if err != nil {
		return err
	}
	if car.Source != "acd" {
		return writeFolder(filepath.Join(dir, "data"), car.Files)
	}
	archive := filepath.Join(dir, "data.acd")
	backup := archive + BackupSuffix
	if isFile(archive) {
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			if err := uispecs.CopyFile(archive, backup); err != nil {
				return err
			}
		}
	}
	tmp := filepath.Join(dir, "data.acd.tmp")
	if err := acd.Write(tmp, car.Files, car.Header); err != nil {
		return err
	}
	return os.Rename(tmp, archive)
}

// ExportFolder unpacks data.acd into the car's data folder.
func (s *Store) ExportFolder(name string) (string, error) {
	car, err := s.Load(name)
	if err != nil {
		return "", err
	}
	dir, _ := s.CarDir(name)
	target := filepath.Join(dir, "data")
	return target, writeFolder(target, car.Files)
}

func writeFolder(folder string, files *acd.Files) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	for _, name := range files.Names {
		if err := safeFile(name); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(folder, name), files.Data[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// RestoreBackup puts back the original data.acd and ui_car.json.
func (s *Store) RestoreBackup(name string) error {
	dir, err := s.CarDir(name)
	if err != nil {
		return err
	}
	backup := filepath.Join(dir, "data.acd"+BackupSuffix)
	if !isFile(backup) {
		return errf("no hay copia de seguridad que restaurar")
	}
	if err := uispecs.CopyFile(backup, filepath.Join(dir, "data.acd")); err != nil {
		return err
	}
	ui := filepath.Join(dir, "ui", "ui_car.json")
	if isFile(ui + BackupSuffix) {
		return uispecs.CopyFile(ui+BackupSuffix, ui)
	}
	return nil
}

// UpdateUI refreshes in-game specs. It returns a warning instead of failing.
func (s *Store) UpdateUI(name string, t *tuning.Tuning) string {
	dir, err := s.CarDir(name)
	if err == nil {
		var mass *float64
		if t.Car.Mass != nil {
			m := float64(*t.Car.Mass)
			mass = &m
		}
		err = uispecs.UpdateFile(filepath.Join(dir, "ui", "ui_car.json"), tuning.Compute(t), mass)
	}
	if err != nil {
		return "No se actualizaron los datos del menú del juego: " + err.Error()
	}
	return ""
}

// HasBackup reports whether the car has an original data.acd backup.
func (s *Store) HasBackup(name string) bool {
	dir, err := s.CarDir(name)
	return err == nil && isFile(filepath.Join(dir, "data.acd"+BackupSuffix))
}

var vdfPath = regexp.MustCompile(`"path"\s+"((?:[^"\\]|\\.)*)"`)

// SteamRoots lists the usual Steam install folders.
func SteamRoots() []string {
	home, _ := os.UserHomeDir()
	return []string{
		`C:\Program Files (x86)\Steam`,
		`C:\Program Files\Steam`,
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".local", "share", "Steam"),
	}
}

// SteamLibraryCarsDirs finds AC cars folders in every Steam library listed by
// libraryfolders.vdf under the given roots.
func SteamLibraryCarsDirs(roots []string) []string {
	var found []string
	seen := map[string]bool{}
	for _, root := range roots {
		libraries := []string{root}
		if raw, err := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf")); err == nil {
			for _, m := range vdfPath.FindAllStringSubmatch(string(raw), -1) {
				libraries = append(libraries, strings.ReplaceAll(m[1], `\\`, `\`))
			}
		}
		for _, lib := range libraries {
			cars := filepath.Join(lib, "steamapps", "common", "assettocorsa", "content", "cars")
			if !isDir(cars) {
				continue
			}
			key := cars
			if r, err := filepath.EvalSymlinks(cars); err == nil {
				key = r
			}
			if !seen[key] {
				seen[key] = true
				found = append(found, cars)
			}
		}
	}
	return found
}

// DefaultCarsDirs returns detected AC cars folders.
func DefaultCarsDirs() []string { return SteamLibraryCarsDirs(SteamRoots()) }
