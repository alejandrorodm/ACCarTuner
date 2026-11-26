// Package uispecs keeps ui/ui_car.json (the specs shown in game menus) in step
// with tuning. Only power-related specs and curves are rewritten; top speed
// and acceleration depend on aero and grip, which this tool does not simulate.
package uispecs

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"unicode/utf8"

	"accartuner/internal/ojson"
	"accartuner/internal/tuning"
)

// DriverMassKg is subtracted from TOTALMASS: menus show the car alone.
const DriverMassKg = 75

// BackupSuffix names the one-time backup of the original file.
const BackupSuffix = ".bak"

// Error is a problem with ui_car.json shown to the user.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

var (
	trailingComma = regexp.MustCompile(`,\s*([}\]])`)
	numberRe      = regexp.MustCompile(`\d+(?:[.,]\d+)?`)
)

// DecodeText reads UTF-8 (with or without BOM) and falls back to Latin-1.
func DecodeText(raw []byte) string {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if utf8.Valid(raw) {
		return string(raw)
	}
	r := make([]rune, len(raw))
	for i, c := range raw {
		r[i] = rune(c)
	}
	return string(r)
}

// Load parses ui_car.json, tolerating raw control characters in strings and
// trailing commas.
func Load(raw []byte) (*ojson.Value, error) {
	text := DecodeText(raw)
	for _, candidate := range []string{text, trailingComma.ReplaceAllString(text, "$1")} {
		if v, err := ojson.Parse(candidate); err == nil && v.IsObject() {
			return v, nil
		}
	}
	return nil, &Error{"ui_car.json no es un JSON válido"}
}

// roundInt rounds half to even, like Python's round().
func roundInt(v float64) int64 { return int64(math.RoundToEven(v)) }

func restyle(old *ojson.Value, value, unit string) *ojson.Value {
	if old != nil && old.Kind == ojson.String {
		if loc := numberRe.FindStringIndex(old.Str); loc != nil {
			return ojson.Str(old.Str[:loc[0]] + value + old.Str[loc[1]:])
		}
	}
	return ojson.Str(value + unit)
}

func curve(points [][2]float64, existing *ojson.Value) *ojson.Value {
	asText := len(existing.Arr) > 0 && existing.Arr[0].Kind == ojson.Array &&
		len(existing.Arr[0].Arr) > 0 && existing.Arr[0].Arr[0].Kind == ojson.String
	out := ojson.Arr()
	out.Arr = []*ojson.Value{}
	for _, p := range points {
		rpm, val := roundInt(p[0]), roundInt(p[1])
		if asText {
			out.Arr = append(out.Arr, ojson.Arr(ojson.Str(strconv.FormatInt(rpm, 10)), ojson.Str(strconv.FormatInt(val, 10))))
		} else {
			out.Arr = append(out.Arr, ojson.Arr(ojson.Int(rpm), ojson.Int(val)))
		}
	}
	return out
}

// Update rewrites power-related specs and curves in data.
func Update(data *ojson.Value, perf tuning.Performance, mass *float64) {
	specs := data.Get("specs")
	if !specs.IsObject() {
		specs = ojson.NewObject()
		data.Set("specs", specs)
	}
	hp := roundInt(perf.PeakHP)
	specs.Set("bhp", restyle(specs.Get("bhp"), strconv.FormatInt(hp, 10), "bhp"))
	specs.Set("torque", restyle(specs.Get("torque"), strconv.FormatInt(roundInt(perf.PeakNm), 10), "Nm"))
	if mass != nil && *mass != 0 {
		weight := roundInt(*mass - DriverMassKg)
		specs.Set("weight", restyle(specs.Get("weight"), strconv.FormatInt(weight, 10), "kg"))
		if hp > 0 {
			specs.Set("pwratio", restyle(specs.Get("pwratio"), strconv.FormatFloat(float64(weight)/float64(hp), 'f', 2, 64), "kg/hp"))
		}
	}
	for _, c := range []struct {
		key    string
		points [][2]float64
	}{{"torqueCurve", perf.TorqueCurve}, {"powerCurve", perf.PowerCurve}} {
		if existing := data.Get(c.key); existing != nil && existing.Kind == ojson.Array {
			data.Set(c.key, curve(c.points, existing))
		}
	}
}

// UpdateFile rewrites ui_car.json, keeping the first original as a backup.
// The file is left untouched when it can't be parsed.
func UpdateFile(path string, perf tuning.Performance, mass *float64) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return &Error{"no se encuentra ui/ui_car.json"}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	data, err := Load(raw)
	if err != nil {
		return err
	}
	Update(data, perf, mass)
	backup := path + BackupSuffix
	if _, err := os.Stat(backup); os.IsNotExist(err) {
		if err := CopyFile(path, backup); err != nil {
			return fmt.Errorf("no se pudo crear la copia de seguridad: %w", err)
		}
	}
	return os.WriteFile(path, []byte(ojson.Marshal(data, "  ")+"\n"), 0o644)
}

// CopyFile copies src to dst, keeping the modification time.
func CopyFile(src, dst string) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, raw, info.Mode().Perm()); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}
