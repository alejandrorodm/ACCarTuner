// Package server exposes the tuner's JSON API and web UI over local HTTP.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"accartuner/internal/acd"
	"accartuner/internal/ojson"
	"accartuner/internal/store"
	"accartuner/internal/tuning"
	"accartuner/internal/uispecs"
	"accartuner/internal/updater"
)

const maxBody = 8 << 20

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

var errNeedsSetup = errors.New("needs setup")

// Updater checks for and installs new versions of the app.
type Updater interface {
	Check(ctx context.Context) (updater.Status, error)
	Apply(ctx context.Context) (string, error)
}

// App holds the current cars folder, which can change at runtime.
type App struct {
	Updater   Updater // nil disables /api/update
	OnRestart func()  // called after an update was installed

	mu        sync.RWMutex
	store     *store.Store
	OnCarsDir func(dir string)
}

// NewApp starts with an optional store; nil means the UI asks for a folder.
func NewApp(s *store.Store, onCarsDir func(string)) *App {
	return &App{store: s, OnCarsDir: onCarsDir}
}

func (a *App) current() (*store.Store, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.store == nil {
		return nil, errNeedsSetup
	}
	return a.store, nil
}

func (a *App) carsDir() any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.store == nil {
		return nil
	}
	return a.store.CarsDir
}

// SetCarsDir switches to a new cars folder.
func (a *App) SetCarsDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return &httpError{400, "elige una carpeta"}
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, dir[1:])
		}
	}
	s, err := store.New(dir)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.store = s
	a.mu.Unlock()
	if a.OnCarsDir != nil {
		a.OnCarsDir(s.CarsDir)
	}
	return nil
}

// Handler serves the API and the static UI from web.
func Handler(app *App, web fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if err := checkOrigin(r); err != nil {
			writeError(w, err)
			return
		}
		parts, err := splitPath(r.URL.EscapedPath())
		if err == nil {
			err = route(app, web, w, r, parts)
		}
		if err != nil {
			writeError(w, err)
		}
	})
}

func splitPath(escaped string) ([]string, error) {
	var parts []string
	for _, p := range strings.Split(escaped, "/") {
		if p == "" {
			continue
		}
		u, err := url.PathUnescape(p)
		if err != nil {
			return nil, &httpError{400, "ruta no válida"}
		}
		parts = append(parts, u)
	}
	return parts, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b)
}

func writeError(w http.ResponseWriter, err error) {
	var he *httpError
	var se *store.Error
	var te *tuning.Error
	var ae *acd.Error
	var ue *uispecs.Error
	var upe *updater.Error
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.Is(err, errNeedsSetup):
		writeJSON(w, 409, map[string]any{"error": "elige la carpeta de coches de Assetto Corsa", "needs_setup": true})
	case errors.As(err, &he):
		writeJSON(w, he.status, map[string]string{"error": he.msg})
	case errors.As(err, &se), errors.As(err, &te), errors.As(err, &ae), errors.As(err, &ue), errors.As(err, &upe):
		writeJSON(w, 400, map[string]string{"error": err.Error()})
	case errors.As(err, &syn), errors.As(err, &typ), errors.Is(err, io.ErrUnexpectedEOF):
		writeJSON(w, 400, map[string]string{"error": "datos no válidos: " + err.Error()})
	default:
		writeJSON(w, 500, map[string]string{"error": "error inesperado: " + err.Error()})
	}
}

func readBody(r *http.Request, v any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxBody {
		return &httpError{400, "la solicitud es demasiado grande"}
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = []byte("{}")
	}
	var probe any
	if err := json.Unmarshal(raw, &probe); err != nil {
		return err
	}
	if _, ok := probe.(map[string]any); !ok {
		return &httpError{400, "se esperaba un objeto JSON"}
	}
	return json.Unmarshal(raw, v)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return false
}

func route(app *App, web fs.FS, w http.ResponseWriter, r *http.Request, parts []string) error {
	method := r.Method
	if method == http.MethodGet && (len(parts) == 0 || parts[0] != "api") {
		return serveStatic(web, w, parts)
	}
	if len(parts) == 2 && parts[0] == "api" && parts[1] == "config" {
		switch method {
		case http.MethodPost:
			var body struct {
				CarsDir any `json:"cars_dir"`
			}
			if err := readBody(r, &body); err != nil {
				return err
			}
			dir, _ := body.CarsDir.(string)
			if err := app.SetCarsDir(dir); err != nil {
				return err
			}
		case http.MethodGet:
		default:
			return &httpError{404, "no encontrado"}
		}
		writeJSON(w, 200, map[string]any{"cars_dir": app.carsDir()})
		return nil
	}
	if len(parts) == 2 && parts[0] == "api" && parts[1] == "update" && app.Updater != nil {
		return updateRoute(app, w, r)
	}
	if len(parts) < 2 || parts[0] != "api" || parts[1] != "cars" {
		return &httpError{404, "no encontrado"}
	}
	s, err := app.current()
	if err != nil {
		return err
	}
	rest := parts[2:]
	if method == http.MethodGet && len(rest) == 0 {
		cars, err := s.List()
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"cars_dir": s.CarsDir, "cars": cars})
		return nil
	}
	if len(rest) == 0 {
		return &httpError{404, "no encontrado"}
	}
	name, action := rest[0], rest[1:]

	switch {
	case method == http.MethodGet && len(action) == 0:
		p, err := carPayload(s, name)
		if err != nil {
			return err
		}
		writeJSON(w, 200, p)
	case method == http.MethodGet && len(action) == 2 && action[0] == "files":
		car, err := s.Load(name)
		if err != nil {
			return err
		}
		data, ok := car.Files.Get(action[1])
		if !ok {
			return &httpError{404, "archivo no encontrado"}
		}
		writeJSON(w, 200, map[string]string{"name": action[1], "text": latin1Decode(data)})
	case method == http.MethodPut && len(action) == 2 && action[0] == "files":
		car, err := s.Load(name)
		if err != nil {
			return err
		}
		if _, ok := car.Files.Get(action[1]); !ok {
			return &httpError{404, "archivo no encontrado"}
		}
		var body struct {
			Text any `json:"text"`
		}
		if err := readBody(r, &body); err != nil {
			return err
		}
		text, _ := body.Text.(string)
		encoded, err := latin1Encode(text)
		if err != nil {
			return err
		}
		car.Files.Set(action[1], encoded)
		if err := s.Save(car); err != nil {
			return err
		}
		p, err := carPayload(s, name)
		if err != nil {
			return err
		}
		writeJSON(w, 200, p)
	case method == http.MethodPost && len(action) == 1 && action[0] == "tuning":
		var body struct {
			Tuning   *tuning.Tuning `json:"tuning"`
			UpdateUI any            `json:"update_ui"`
		}
		if err := readBody(r, &body); err != nil {
			return err
		}
		if body.Tuning == nil {
			body.Tuning = &tuning.Tuning{}
		}
		car, err := s.Load(name)
		if err != nil {
			return err
		}
		out, err := tuning.Apply(car.Files, body.Tuning)
		if err != nil {
			return err
		}
		car.Files = out
		if err := s.Save(car); err != nil {
			return err
		}
		var warning any
		if truthy(body.UpdateUI) {
			saved, err := tuning.Read(car.Files)
			if err != nil {
				return err
			}
			if msg := s.UpdateUI(name, saved); msg != "" {
				warning = msg
			}
		}
		p, err := carPayload(s, name)
		if err != nil {
			return err
		}
		p["ui_warning"] = warning
		writeJSON(w, 200, p)
	case method == http.MethodGet && len(action) == 1 && action[0] == "badge":
		path, err := s.BadgePath(name)
		if err != nil {
			return &httpError{404, err.Error()}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=300")
		w.Write(data)
	case len(action) >= 1 && action[0] == "versions":
		return versionsRoute(s, w, r, name, action[1:])
	case method == http.MethodPost && len(action) == 1 && action[0] == "export":
		folder, err := s.ExportFolder(name)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]string{"folder": folder})
	case method == http.MethodPost && len(action) == 1 && action[0] == "restore":
		if !s.HasBackup(name) {
			return s.RestoreBackup(name) // reports the missing backup
		}
		if _, err := s.CreateVersion(name, "Antes de restaurar «Original del juego»", "", true); err != nil {
			return err
		}
		if err := s.RestoreBackup(name); err != nil {
			return err
		}
		p, err := carPayload(s, name)
		if err != nil {
			return err
		}
		writeJSON(w, 200, p)
	default:
		return &httpError{404, "no encontrado"}
	}
	return nil
}

func carPayload(s *store.Store, name string) (map[string]any, error) {
	car, err := s.Load(name)
	if err != nil {
		return nil, err
	}
	dir, _ := s.CarDir(name)
	p := map[string]any{
		"id":           name,
		"source":       car.Source,
		"files":        car.Files.Names,
		"has_backup":   s.HasBackup(name),
		"tuning":       nil,
		"tuning_error": nil,
		"ui_specs":     uiSpecs(filepath.Join(dir, "ui", "ui_car.json")),
		"ui_warning":   nil,
	}
	if car.Files.Names == nil {
		p["files"] = []string{}
	}
	t, err := tuning.Read(car.Files)
	if err != nil {
		p["tuning_error"] = err.Error()
	} else {
		p["tuning"] = t
	}
	return p, nil
}

func uiSpecs(path string) any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	data, err := uispecs.Load(raw)
	if err != nil {
		return nil
	}
	specs := data.Get("specs")
	if !specs.IsObject() {
		return nil
	}
	return json.RawMessage(ojson.Marshal(specs, ""))
}

// Files are kept as raw bytes; the editor shows them byte-per-character
// (Latin-1) so any encoding round-trips unchanged.
func latin1Decode(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func latin1Encode(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			return nil, &httpError{400, "el texto contiene caracteres que no se pueden guardar en este archivo: " + string(r)}
		}
		out = append(out, byte(r))
	}
	return out, nil
}

func serveStatic(web fs.FS, w http.ResponseWriter, parts []string) error {
	rel := path.Join(parts...)
	if rel == "" || rel == "." {
		rel = "index.html"
	}
	if !fs.ValidPath(rel) {
		return &httpError{404, "no encontrado"}
	}
	data, err := fs.ReadFile(web, rel)
	if err != nil {
		return &httpError{404, "no encontrado"}
	}
	ctype := mime.TypeByExtension(path.Ext(rel))
	switch path.Ext(rel) {
	case ".js":
		ctype = "text/javascript; charset=utf-8"
	case ".html":
		ctype = "text/html; charset=utf-8"
	case ".css":
		ctype = "text/css; charset=utf-8"
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Write(data)
	return nil
}

func versionsList(s *store.Store, name string) (map[string]any, error) {
	list, err := s.ListVersions(name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"versions": list, "has_original": s.HasBackup(name)}, nil
}

// versionsRoute handles /api/cars/<car>/versions[/<id>[/restore]].
func versionsRoute(s *store.Store, w http.ResponseWriter, r *http.Request, name string, rest []string) error {
	switch {
	case r.Method == http.MethodGet && len(rest) == 0:
		out, err := versionsList(s, name)
		if err != nil {
			return err
		}
		writeJSON(w, 200, out)
	case r.Method == http.MethodPost && len(rest) == 0:
		var body struct {
			Name any `json:"name"`
			Note any `json:"note"`
		}
		if err := readBody(r, &body); err != nil {
			return err
		}
		label, _ := body.Name.(string)
		note, _ := body.Note.(string)
		v, err := s.CreateVersion(name, label, note, false)
		if err != nil {
			return err
		}
		out, err := versionsList(s, name)
		if err != nil {
			return err
		}
		out["created"] = v
		writeJSON(w, 200, out)
	case r.Method == http.MethodGet && len(rest) == 1:
		v, t, err := s.VersionTuning(name, rest[0])
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"version": v, "tuning": t})
	case r.Method == http.MethodPost && len(rest) == 2 && rest[1] == "restore":
		if err := s.RestoreVersion(name, rest[0]); err != nil {
			return err
		}
		p, err := carPayload(s, name)
		if err != nil {
			return err
		}
		writeJSON(w, 200, p)
	case r.Method == http.MethodDelete && len(rest) == 1:
		if err := s.DeleteVersion(name, rest[0]); err != nil {
			return err
		}
		out, err := versionsList(s, name)
		if err != nil {
			return err
		}
		writeJSON(w, 200, out)
	default:
		return &httpError{404, "no encontrado"}
	}
	return nil
}

// updateRoute reports the latest release (GET) or installs it (POST).
func updateRoute(app *App, w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		st, err := app.Updater.Check(r.Context())
		if err != nil {
			st.Error = err.Error() // offline or GitHub down: not fatal for the UI
		}
		writeJSON(w, 200, st)
	case http.MethodPost:
		version, err := app.Updater.Apply(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"version": version, "restarting": app.OnRestart != nil})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if app.OnRestart != nil {
			go app.OnRestart()
		}
	default:
		return &httpError{404, "no encontrado"}
	}
	return nil
}

// checkOrigin keeps other websites away from this local server: the Host
// must be a loopback name (blocks DNS rebinding) and requests that change
// data must come from the app's own page.
func checkOrigin(r *http.Request) error {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return &httpError{403, "acceso no permitido"}
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return &httpError{403, "acceso no permitido desde otra página"}
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		return &httpError{403, "acceso no permitido desde otra página"}
	}
	return nil
}
