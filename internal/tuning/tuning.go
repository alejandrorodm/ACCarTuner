// Package tuning is the editable subset of a car's physics. Read turns raw
// data files into a model; Apply writes an edited model back, touching only
// values that changed.
package tuning

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"accartuner/internal/acd"
	"accartuner/internal/ini"
	"accartuner/internal/lut"
)

// MaxGears is the highest supported forward gear count.
const MaxGears = 10

// HPFactor converts Nm·rpm to mechanical horsepower.
const HPFactor = 7120.9

// TractionTypes lists valid drivetrain layouts.
var TractionTypes = []string{"RWD", "FWD", "AWD", "AWD2"}

// Error is a validation or data error shown to the user.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errf(format string, a ...any) error { return &Error{fmt.Sprintf(format, a...)} }

// Num is a number that also accepts numeric strings when decoded from JSON.
type Num float64

// UnmarshalJSON accepts a JSON number or a string holding one.
func (n *Num) UnmarshalJSON(b []byte) error {
	var f float64
	if err := json.Unmarshal(b, &f); err == nil {
		*n = Num(f)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		if v, ok := ini.ParseNumber(s); ok {
			*n = Num(v)
			return nil
		}
	}
	return errf("valor no numérico: %s", string(b))
}

// MarshalJSON keeps integers without a fraction.
func (n Num) MarshalJSON() ([]byte, error) {
	f := float64(n)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatFloat(f, 'g', -1, 64)), nil
}

func ptr(v float64, ok bool) *Num {
	if !ok {
		return nil
	}
	n := Num(v)
	return &n
}

type Turbo struct {
	MaxBoost        *Num `json:"max_boost"`
	Wastegate       *Num `json:"wastegate"`
	DisplayMaxBoost *Num `json:"display_max_boost"`
	ReferenceRPM    *Num `json:"reference_rpm"`
	Gamma           *Num `json:"gamma"`
	LagUp           *Num `json:"lag_up"`
	LagDn           *Num `json:"lag_dn"`
}

type Engine struct {
	Limiter              *Num     `json:"limiter"`
	Minimum              *Num     `json:"minimum"`
	Inertia              *Num     `json:"inertia"`
	LimiterHz            *Num     `json:"limiter_hz"`
	RPMDamageThreshold   *Num     `json:"rpm_damage_threshold"`
	TurboDamageThreshold *Num     `json:"turbo_damage_threshold"`
	PowerCurveFile       string   `json:"power_curve_file"`
	PowerCurve           [][]*Num `json:"power_curve"`
	Turbos               []Turbo  `json:"turbos"`
}

type Drivetrain struct {
	Final           *Num    `json:"final"`
	Reverse         *Num    `json:"reverse"`
	ShiftUpMs       *Num    `json:"shift_up_ms"`
	ShiftDnMs       *Num    `json:"shift_dn_ms"`
	DiffPower       *Num    `json:"diff_power"`
	DiffCoast       *Num    `json:"diff_coast"`
	DiffPreload     *Num    `json:"diff_preload"`
	ClutchMaxTorque *Num    `json:"clutch_max_torque"`
	AutoShiftUp     *Num    `json:"auto_shift_up"`
	AutoShiftDown   *Num    `json:"auto_shift_down"`
	Traction        *string `json:"traction"`
	Gears           []*Num  `json:"gears"`
}

type Car struct {
	Mass       *Num   `json:"mass"`
	Fuel       *Num   `json:"fuel"`
	MaxFuel    *Num   `json:"max_fuel"`
	ScreenName string `json:"screen_name"`
}

type Radius struct {
	Front *Num `json:"front"`
	Rear  *Num `json:"rear"`
}

type Tyres struct {
	Radius Radius `json:"radius"`
}

// Tuning is the full model exchanged with the UI.
type Tuning struct {
	Engine     Engine     `json:"engine"`
	Drivetrain Drivetrain `json:"drivetrain"`
	Car        Car        `json:"car"`
	Tyres      Tyres      `json:"tyres"`
}

type field[T any] struct {
	label, section, key string
	get                 func(*T) **Num
}

var engineFields = []field[Engine]{
	{"limiter", "ENGINE_DATA", "LIMITER", func(e *Engine) **Num { return &e.Limiter }},
	{"minimum", "ENGINE_DATA", "MINIMUM", func(e *Engine) **Num { return &e.Minimum }},
	{"inertia", "ENGINE_DATA", "INERTIA", func(e *Engine) **Num { return &e.Inertia }},
	{"limiter_hz", "ENGINE_DATA", "LIMITER_HZ", func(e *Engine) **Num { return &e.LimiterHz }},
	{"rpm_damage_threshold", "DAMAGE", "RPM_THRESHOLD", func(e *Engine) **Num { return &e.RPMDamageThreshold }},
	{"turbo_damage_threshold", "DAMAGE", "TURBO_BOOST_THRESHOLD", func(e *Engine) **Num { return &e.TurboDamageThreshold }},
}

var turboFields = []field[Turbo]{
	{"max_boost", "", "MAX_BOOST", func(t *Turbo) **Num { return &t.MaxBoost }},
	{"wastegate", "", "WASTEGATE", func(t *Turbo) **Num { return &t.Wastegate }},
	{"display_max_boost", "", "DISPLAY_MAX_BOOST", func(t *Turbo) **Num { return &t.DisplayMaxBoost }},
	{"reference_rpm", "", "REFERENCE_RPM", func(t *Turbo) **Num { return &t.ReferenceRPM }},
	{"gamma", "", "GAMMA", func(t *Turbo) **Num { return &t.Gamma }},
	{"lag_up", "", "LAG_UP", func(t *Turbo) **Num { return &t.LagUp }},
	{"lag_dn", "", "LAG_DN", func(t *Turbo) **Num { return &t.LagDn }},
}

var driveFields = []field[Drivetrain]{
	{"final", "GEARS", "FINAL", func(d *Drivetrain) **Num { return &d.Final }},
	{"reverse", "GEARS", "GEAR_R", func(d *Drivetrain) **Num { return &d.Reverse }},
	{"shift_up_ms", "GEARBOX", "CHANGE_UP_TIME", func(d *Drivetrain) **Num { return &d.ShiftUpMs }},
	{"shift_dn_ms", "GEARBOX", "CHANGE_DN_TIME", func(d *Drivetrain) **Num { return &d.ShiftDnMs }},
	{"diff_power", "DIFFERENTIAL", "POWER", func(d *Drivetrain) **Num { return &d.DiffPower }},
	{"diff_coast", "DIFFERENTIAL", "COAST", func(d *Drivetrain) **Num { return &d.DiffCoast }},
	{"diff_preload", "DIFFERENTIAL", "PRELOAD", func(d *Drivetrain) **Num { return &d.DiffPreload }},
	{"clutch_max_torque", "CLUTCH", "MAX_TORQUE", func(d *Drivetrain) **Num { return &d.ClutchMaxTorque }},
	{"auto_shift_up", "AUTO_SHIFTER", "UP", func(d *Drivetrain) **Num { return &d.AutoShiftUp }},
	{"auto_shift_down", "AUTO_SHIFTER", "DOWN", func(d *Drivetrain) **Num { return &d.AutoShiftDown }},
}

var carFields = []field[Car]{
	{"mass", "BASIC", "TOTALMASS", func(c *Car) **Num { return &c.Mass }},
	{"fuel", "FUEL", "FUEL", func(c *Car) **Num { return &c.Fuel }},
	{"max_fuel", "FUEL", "MAX_FUEL", func(c *Car) **Num { return &c.MaxFuel }},
}

func text(files *acd.Files, name string) (string, error) {
	b, ok := files.Get(name)
	if !ok {
		return "", errf("%s no está en los datos del coche", name)
	}
	return string(b), nil
}

var turboSection = regexp.MustCompile(`^TURBO_(\d+)$`)

func turboSections(doc *ini.Doc) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range doc.Sections() {
		if turboSection.MatchString(s) && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.Atoi(turboSection.FindStringSubmatch(out[i])[1])
		b, _ := strconv.Atoi(turboSection.FindStringSubmatch(out[j])[1])
		return a < b
	})
	return out
}

func powerFile(engine *ini.Doc) string {
	if v, ok := engine.Get("HEADER", "POWER_CURVE"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return "power.lut"
}

// FixText shows UTF-8 text correctly while files stay raw bytes; other bytes
// are read as Latin-1.
func FixText(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	r := make([]rune, len(raw))
	for i := 0; i < len(raw); i++ {
		r[i] = rune(raw[i])
	}
	return string(r)
}

func readFields[T any](doc *ini.Doc, target *T, fields []field[T]) {
	for _, f := range fields {
		*f.get(target) = ptr(doc.GetFloat(f.section, f.key))
	}
}

// Read extracts the tuning model from car data files.
func Read(files *acd.Files) (*Tuning, error) {
	engText, err := text(files, "engine.ini")
	if err != nil {
		return nil, err
	}
	driveText, err := text(files, "drivetrain.ini")
	if err != nil {
		return nil, err
	}
	carText, err := text(files, "car.ini")
	if err != nil {
		return nil, err
	}
	engine, drive, car := ini.Parse(engText), ini.Parse(driveText), ini.Parse(carText)
	t := &Tuning{}

	readFields(engine, &t.Engine, engineFields)
	t.Engine.PowerCurveFile = powerFile(engine)
	t.Engine.PowerCurve = [][]*Num{}
	if raw, ok := files.Get(t.Engine.PowerCurveFile); ok {
		for _, p := range lut.Parse(string(raw)) {
			t.Engine.PowerCurve = append(t.Engine.PowerCurve, []*Num{ptr(p[0], true), ptr(p[1], true)})
		}
	}
	t.Engine.Turbos = []Turbo{}
	for _, section := range turboSections(engine) {
		var tb Turbo
		for _, f := range turboFields {
			*f.get(&tb) = ptr(engine.GetFloat(section, f.key))
		}
		t.Engine.Turbos = append(t.Engine.Turbos, tb)
	}

	readFields(drive, &t.Drivetrain, driveFields)
	traction := "RWD"
	if v, ok := drive.Get("TRACTION", "TYPE"); ok && v != "" {
		traction = strings.ToUpper(v)
	}
	t.Drivetrain.Traction = &traction
	count := 0
	if v, ok := drive.GetFloat("GEARS", "COUNT"); ok {
		count = int(v)
	}
	t.Drivetrain.Gears = []*Num{}
	for i := 1; i <= count; i++ {
		t.Drivetrain.Gears = append(t.Drivetrain.Gears, ptr(drive.GetFloat("GEARS", fmt.Sprintf("GEAR_%d", i))))
	}

	readFields(car, &t.Car, carFields)
	if v, ok := car.Get("INFO", "SCREEN_NAME"); ok {
		t.Car.ScreenName = FixText(v)
	}

	if raw, ok := files.Get("tyres.ini"); ok {
		tyres := ini.Parse(string(raw))
		t.Tyres.Radius.Front = ptr(tyres.GetFloat("FRONT", "RADIUS"))
		t.Tyres.Radius.Rear = ptr(tyres.GetFloat("REAR", "RADIUS"))
	}
	return t, nil
}

func number(v *Num, label string, positive bool) (float64, error) {
	if v == nil {
		return 0, errf("%s: debe ser un número", label)
	}
	f := float64(*v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errf("%s: debe ser un número finito", label)
	}
	if positive && f <= 0 {
		return 0, errf("%s: debe ser mayor que 0", label)
	}
	return f, nil
}

func validate(t *Tuning) error {
	eng, drv := &t.Engine, &t.Drivetrain
	if eng.Limiter != nil && eng.Minimum != nil {
		lim, err := number(eng.Limiter, "limitador", false)
		if err != nil {
			return err
		}
		idle, err := number(eng.Minimum, "ralentí", false)
		if err != nil {
			return err
		}
		if lim <= idle {
			return errf("el limitador debe estar por encima del ralentí")
		}
	}
	if eng.PowerCurve != nil {
		if len(eng.PowerCurve) < 2 {
			return errf("la curva de potencia necesita al menos 2 puntos")
		}
		var rpms []float64
		for _, p := range eng.PowerCurve {
			if len(p) < 2 {
				return errf("cada punto de la curva necesita rpm y torque")
			}
			r, err := number(p[0], "rpm de la curva", false)
			if err != nil {
				return err
			}
			if _, err := number(p[1], "torque de la curva", false); err != nil {
				return err
			}
			rpms = append(rpms, r)
		}
		for i := 1; i < len(rpms); i++ {
			if rpms[i] <= rpms[i-1] {
				return errf("las rpm de la curva de potencia deben ir en orden creciente, sin repetirse")
			}
		}
	}
	if drv.Gears != nil {
		if len(drv.Gears) < 1 || len(drv.Gears) > MaxGears {
			return errf("el número de marchas debe estar entre 1 y %d", MaxGears)
		}
		for i, g := range drv.Gears {
			if _, err := number(g, fmt.Sprintf("marcha %d", i+1), true); err != nil {
				return err
			}
		}
	}
	if drv.Final != nil {
		if _, err := number(drv.Final, "grupo final", true); err != nil {
			return err
		}
	}
	if drv.Traction != nil && !validTraction(*drv.Traction) {
		return errf("la tracción debe ser una de estas: %s", strings.Join(TractionTypes, ", "))
	}
	if t.Car.Mass != nil {
		if _, err := number(t.Car.Mass, "masa", true); err != nil {
			return err
		}
	}
	return nil
}

func validTraction(s string) bool {
	for _, t := range TractionTypes {
		if strings.ToUpper(s) == t {
			return true
		}
	}
	return false
}

func setIfChanged(doc *ini.Doc, section, key string, value *Num, label string) error {
	if value == nil {
		return nil
	}
	n, err := number(value, label, false)
	if err != nil {
		return err
	}
	if cur, ok := doc.GetFloat(section, key); ok && math.Abs(cur-n) < 1e-9 {
		return nil
	}
	doc.Set(section, key, ini.FormatNumber(n), "")
	return nil
}

func applyFields[T any](doc *ini.Doc, data *T, fields []field[T]) error {
	for _, f := range fields {
		if err := setIfChanged(doc, f.section, f.key, *f.get(data), f.label); err != nil {
			return err
		}
	}
	return nil
}

// Apply returns a new file set with the tuning applied. Input is not modified.
func Apply(files *acd.Files, t *Tuning) (*acd.Files, error) {
	if err := validate(t); err != nil {
		return nil, err
	}
	out := files.Clone()

	engText, err := text(files, "engine.ini")
	if err != nil {
		return nil, err
	}
	engine := ini.Parse(engText)
	if err := applyFields(engine, &t.Engine, engineFields); err != nil {
		return nil, err
	}
	sections := turboSections(engine)
	for i := 0; i < len(sections) && i < len(t.Engine.Turbos); i++ {
		for _, f := range turboFields {
			if err := setIfChanged(engine, sections[i], f.key, *f.get(&t.Engine.Turbos[i]), sections[i]+" "+f.label); err != nil {
				return nil, err
			}
		}
	}
	out.Set("engine.ini", []byte(engine.String()))

	if t.Engine.PowerCurve != nil {
		name := powerFile(engine)
		points := make([]lut.Point, len(t.Engine.PowerCurve))
		for i, p := range t.Engine.PowerCurve {
			points[i] = lut.Point{float64(*p[0]), float64(*p[1])}
		}
		old, exists := files.Get(name)
		if !exists || !samePoints(lut.Parse(string(old)), points) {
			out.Set(name, []byte(lut.Format(points)))
		}
	}

	driveText, err := text(files, "drivetrain.ini")
	if err != nil {
		return nil, err
	}
	drive := ini.Parse(driveText)
	if err := applyFields(drive, &t.Drivetrain, driveFields); err != nil {
		return nil, err
	}
	if tr := t.Drivetrain.Traction; tr != nil && *tr != "" {
		cur, _ := drive.Get("TRACTION", "TYPE")
		if strings.ToUpper(*tr) != strings.ToUpper(cur) {
			drive.Set("TRACTION", "TYPE", strings.ToUpper(*tr), "")
		}
	}
	if gears := t.Drivetrain.Gears; gears != nil {
		oldCount := 0
		if v, ok := drive.GetFloat("GEARS", "COUNT"); ok {
			oldCount = int(v)
		}
		if len(gears) != oldCount {
			drive.Set("GEARS", "COUNT", strconv.Itoa(len(gears)), "")
		}
		for i, ratio := range gears {
			key := fmt.Sprintf("GEAR_%d", i+1)
			label := fmt.Sprintf("marcha %d", i+1)
			if _, ok := drive.Get("GEARS", key); !ok {
				prev := "GEAR_R"
				if i > 0 {
					prev = fmt.Sprintf("GEAR_%d", i)
				}
				n, err := number(ratio, label, false)
				if err != nil {
					return nil, err
				}
				drive.Set("GEARS", key, ini.FormatNumber(n), prev)
			} else if err := setIfChanged(drive, "GEARS", key, ratio, label); err != nil {
				return nil, err
			}
		}
		for i := len(gears) + 1; i <= oldCount; i++ {
			drive.Remove("GEARS", fmt.Sprintf("GEAR_%d", i))
		}
	}
	out.Set("drivetrain.ini", []byte(drive.String()))

	carText, err := text(files, "car.ini")
	if err != nil {
		return nil, err
	}
	car := ini.Parse(carText)
	if err := applyFields(car, &t.Car, carFields); err != nil {
		return nil, err
	}
	out.Set("car.ini", []byte(car.String()))
	return out, nil
}

func samePoints(a, b []lut.Point) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func val(n *Num) float64 {
	if n == nil {
		return 0
	}
	return float64(*n)
}

// BoostAt estimates total turbo boost (bar) at rpm; mirrors the web UI.
func BoostAt(rpm float64, turbos []Turbo) float64 {
	total := 0.0
	for _, tb := range turbos {
		maxBoost, ref := val(tb.MaxBoost), val(tb.ReferenceRPM)
		if maxBoost == 0 || ref == 0 {
			continue
		}
		gamma := val(tb.Gamma)
		if gamma == 0 {
			gamma = 1
		}
		boost := maxBoost * math.Min(1, math.Pow(math.Max(rpm, 0)/ref, gamma))
		if wg := val(tb.Wastegate); wg != 0 {
			boost = math.Min(boost, wg)
		}
		total += boost
	}
	return total
}

// Performance holds boost-adjusted curves up to the limiter and their peaks.
type Performance struct {
	TorqueCurve [][2]float64
	PowerCurve  [][2]float64
	PeakNm      float64
	PeakHP      float64
}

// Compute derives performance figures from a tuning model.
func Compute(t *Tuning) Performance {
	limiter := val(t.Engine.Limiter)
	var points, inRange [][2]float64
	for _, p := range t.Engine.PowerCurve {
		if len(p) < 2 || p[0] == nil || p[1] == nil {
			continue
		}
		r, nm := float64(*p[0]), float64(*p[1])
		if r < 0 {
			continue
		}
		points = append(points, [2]float64{r, nm * (1 + BoostAt(r, t.Engine.Turbos))})
	}
	for _, p := range points {
		if limiter == 0 || p[0] <= limiter {
			inRange = append(inRange, p)
		}
	}
	if len(inRange) == 0 {
		inRange = points
	}
	perf := Performance{}
	for i, p := range inRange {
		hp := p[1] * p[0] / HPFactor
		perf.TorqueCurve = append(perf.TorqueCurve, p)
		perf.PowerCurve = append(perf.PowerCurve, [2]float64{p[0], hp})
		if i == 0 || p[1] > perf.PeakNm {
			perf.PeakNm = p[1]
		}
		if i == 0 || hp > perf.PeakHP {
			perf.PeakHP = hp
		}
	}
	return perf
}
