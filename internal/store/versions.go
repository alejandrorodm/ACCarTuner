package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"accartuner/internal/acd"
	"accartuner/internal/tuning"
	"accartuner/internal/uispecs"
)

// VersionsDir is the folder inside each car that holds saved versions.
// Every version is a full snapshot, so it can be restored on its own.
const VersionsDir = "tuner_versions"

const (
	maxVersionName = 80
	maxVersionNote = 1000
	versionMeta    = "version.json"
)

var versionID = regexp.MustCompile(`^\d{8}-\d{6}(-\d+)?$`)

// VersionStats summarises a snapshot for the version list.
type VersionStats struct {
	HP   int64    `json:"hp"`
	Nm   int64    `json:"nm"`
	Mass *float64 `json:"mass"`
}

// Version describes one saved snapshot of a car.
type Version struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Note    string        `json:"note"`
	Created string        `json:"created"`
	Auto    bool          `json:"auto"`
	Stats   *VersionStats `json:"stats"`
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) versionDir(car, id string) (string, error) {
	dir, err := s.CarDir(car)
	if err != nil {
		return "", err
	}
	if !versionID.MatchString(id) {
		return "", errf("versión no encontrada: %s", id)
	}
	path := filepath.Join(dir, VersionsDir, id)
	if !isFile(filepath.Join(path, versionMeta)) {
		return "", errf("versión no encontrada: %s", id)
	}
	return path, nil
}

func readVersion(dir string) (Version, error) {
	var v Version
	raw, err := os.ReadFile(filepath.Join(dir, versionMeta))
	if err == nil {
		err = json.Unmarshal(raw, &v)
	}
	v.ID = filepath.Base(dir)
	return v, err
}

// ListVersions returns a car's versions, newest first.
func (s *Store) ListVersions(car string) ([]Version, error) {
	dir, err := s.CarDir(car)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(dir, VersionsDir))
	if errors.Is(err, os.ErrNotExist) {
		return []Version{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Version{}
	for _, e := range entries {
		if !e.IsDir() || !versionID.MatchString(e.Name()) {
			continue
		}
		if v, err := readVersion(filepath.Join(dir, VersionsDir, e.Name())); err == nil {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return versionLess(out[j].ID, out[i].ID) })
	return out, nil
}

// versionLess orders ids by time, then by collision suffix.
func versionLess(a, b string) bool {
	ab, as, _ := strings.Cut(a, "-")
	bb, bs, _ := strings.Cut(b, "-")
	if ab != bb {
		return ab < bb
	}
	at, an := splitSuffix(as)
	bt, bn := splitSuffix(bs)
	if at != bt {
		return at < bt
	}
	return an < bn
}

func splitSuffix(s string) (string, int) {
	t, n, ok := strings.Cut(s, "-")
	if !ok {
		return t, 1
	}
	var v int
	fmt.Sscanf(n, "%d", &v)
	return t, v
}

func statsFor(files *acd.Files) *VersionStats {
	t, err := tuning.Read(files)
	if err != nil {
		return nil
	}
	perf := tuning.Compute(t)
	st := &VersionStats{HP: roundEven(perf.PeakHP), Nm: roundEven(perf.PeakNm)}
	if t.Car.Mass != nil {
		m := float64(*t.Car.Mass)
		st.Mass = &m
	}
	return st
}

func roundEven(v float64) int64 { return int64(math.RoundToEven(v)) }

// CreateVersion snapshots the car as it is saved on disk.
func (s *Store) CreateVersion(car, name, note string, auto bool) (Version, error) {
	name, note = strings.TrimSpace(name), strings.TrimSpace(note)
	if utf8.RuneCountInString(name) > maxVersionName {
		return Version{}, errf("el nombre de la versión es demasiado largo (máximo %d caracteres)", maxVersionName)
	}
	if utf8.RuneCountInString(note) > maxVersionNote {
		return Version{}, errf("las notas son demasiado largas (máximo %d caracteres)", maxVersionNote)
	}
	data, err := s.Load(car)
	if err != nil {
		return Version{}, err
	}
	carDir, _ := s.CarDir(car)
	if name == "" {
		existing, err := s.ListVersions(car)
		if err != nil {
			return Version{}, err
		}
		manual := 0
		for _, v := range existing {
			if !v.Auto {
				manual++
			}
		}
		name = fmt.Sprintf("Versión %d", manual+1)
	}
	now := s.now()
	root := filepath.Join(carDir, VersionsDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Version{}, err
	}
	id := now.Format("20060102-150405")
	for n := 2; ; n++ {
		if _, err := os.Stat(filepath.Join(root, id)); errors.Is(err, os.ErrNotExist) {
			break
		}
		id = fmt.Sprintf("%s-%d", now.Format("20060102-150405"), n)
	}
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return Version{}, err
	}
	v := Version{ID: id, Name: name, Note: note, Created: now.Format(time.RFC3339), Auto: auto, Stats: statsFor(data.Files)}
	err = os.WriteFile(filepath.Join(dir, "data.acd"), acd.Pack(data.Files, car, data.Header), 0o644)
	if ui := filepath.Join(carDir, "ui", "ui_car.json"); err == nil && isFile(ui) {
		err = uispecs.CopyFile(ui, filepath.Join(dir, "ui_car.json"))
	}
	if err == nil {
		raw, _ := json.MarshalIndent(v, "", "  ")
		err = os.WriteFile(filepath.Join(dir, versionMeta), raw, 0o644)
	}
	if err != nil {
		os.RemoveAll(dir)
		return Version{}, err
	}
	return v, nil
}

func (s *Store) snapshot(car, id string) (Version, *acd.Files, []byte, string, error) {
	dir, err := s.versionDir(car, id)
	if err != nil {
		return Version{}, nil, nil, "", err
	}
	v, err := readVersion(dir)
	if err != nil {
		return Version{}, nil, nil, "", errf("la versión %s está dañada", id)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "data.acd"))
	if err != nil {
		return Version{}, nil, nil, "", errf("la versión %s está dañada", id)
	}
	files, header, err := acd.Unpack(raw, car)
	if err != nil {
		return Version{}, nil, nil, "", err
	}
	return v, files, header, dir, nil
}

// VersionTuning returns a version and the tuning model it holds (nil when
// the snapshot has no readable engine data).
func (s *Store) VersionTuning(car, id string) (Version, *tuning.Tuning, error) {
	v, files, _, _, err := s.snapshot(car, id)
	if err != nil {
		return Version{}, nil, err
	}
	t, _ := tuning.Read(files)
	return v, t, nil
}

// RestoreVersion snapshots the current state, then writes the version back.
func (s *Store) RestoreVersion(car, id string) error {
	v, files, header, dir, err := s.snapshot(car, id)
	if err != nil {
		return err
	}
	if _, err := s.CreateVersion(car, "Antes de restaurar «"+v.Name+"»", "", true); err != nil {
		return err
	}
	current, err := s.Load(car)
	if err != nil {
		return err
	}
	current.Files, current.Header = files, header
	if err := s.Save(current); err != nil {
		return err
	}
	carDir, _ := s.CarDir(car)
	snapUI := filepath.Join(dir, "ui_car.json")
	ui := filepath.Join(carDir, "ui", "ui_car.json")
	if !isFile(snapUI) || !isDir(filepath.Dir(ui)) {
		return nil
	}
	if isFile(ui) && !isFile(ui+BackupSuffix) {
		if err := uispecs.CopyFile(ui, ui+BackupSuffix); err != nil {
			return err
		}
	}
	return uispecs.CopyFile(snapUI, ui)
}

// DeleteVersion removes a saved version.
func (s *Store) DeleteVersion(car, id string) error {
	dir, err := s.versionDir(car, id)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}
