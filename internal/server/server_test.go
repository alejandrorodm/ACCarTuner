package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"accartuner/internal/store"
	"accartuner/internal/updater"
)

func setup(t *testing.T, withStore bool, onDir func(string)) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "testcar"), 0o755)
	raw, _ := os.ReadFile("../../tests/fixtures/testcar/data.acd")
	os.WriteFile(filepath.Join(dir, "testcar", "data.acd"), raw, 0o644)
	var s *store.Store
	if withStore {
		var err error
		if s, err = store.New(dir); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(Handler(NewApp(s, onDir), os.DirFS("../../actuner/web")))
	t.Cleanup(srv.Close)
	resolved, _ := filepath.EvalSymlinks(dir)
	return srv, resolved
}

func call(t *testing.T, srv *httptest.Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestHTTPAPI(t *testing.T) {
	srv, dir := setup(t, true, nil)
	_, cars := call(t, srv, "GET", "/api/cars", nil)
	if cars["cars"].([]any)[0].(map[string]any)["id"] != "testcar" {
		t.Fatalf("cars %v", cars)
	}
	_, car := call(t, srv, "GET", "/api/cars/testcar", nil)
	if car["tuning"].(map[string]any)["engine"].(map[string]any)["limiter"].(float64) != 6500 {
		t.Fatal("limiter")
	}
	status, car := call(t, srv, "POST", "/api/cars/testcar/tuning", map[string]any{"tuning": map[string]any{"engine": map[string]any{"limiter": 7000}}})
	if status != 200 || car["tuning"].(map[string]any)["engine"].(map[string]any)["limiter"].(float64) != 7000 || car["has_backup"] != true {
		t.Fatalf("save: %d %v", status, car["error"])
	}

	ui := filepath.Join(dir, "testcar", "ui", "ui_car.json")
	os.MkdirAll(filepath.Dir(ui), 0o755)
	os.WriteFile(ui, []byte(`{"specs": {"bhp": "160bhp"}}`), 0o644)
	call(t, srv, "POST", "/api/cars/testcar/tuning", map[string]any{"tuning": map[string]any{"engine": map[string]any{"limiter": 7100}}})
	if b, _ := os.ReadFile(ui); string(b) != `{"specs": {"bhp": "160bhp"}}` {
		t.Fatal("ui changed without update_ui")
	}
	status, car = call(t, srv, "POST", "/api/cars/testcar/tuning", map[string]any{"tuning": map[string]any{"engine": map[string]any{"limiter": 7000}}, "update_ui": true})
	if status != 200 || car["ui_warning"] != nil {
		t.Fatalf("update_ui: %d %v", status, car["ui_warning"])
	}
	var onDisk map[string]map[string]string
	b, _ := os.ReadFile(ui)
	json.Unmarshal(b, &onDisk)
	if bhp := car["ui_specs"].(map[string]any)["bhp"]; bhp != onDisk["specs"]["bhp"] || bhp == "160bhp" {
		t.Fatalf("ui_specs %v vs %v", bhp, onDisk)
	}

	status, e := call(t, srv, "POST", "/api/cars/testcar/tuning", map[string]any{"tuning": map[string]any{"drivetrain": map[string]any{"traction": "X"}}})
	if status != 400 || !strings.Contains(e["error"].(string), "tracción") {
		t.Fatalf("validation: %d %v", status, e)
	}
	_, f := call(t, srv, "GET", "/api/cars/testcar/files/ai.ini", nil)
	status, _ = call(t, srv, "PUT", "/api/cars/testcar/files/ai.ini", map[string]any{"text": f["text"].(string) + "\n; edited\n"})
	if _, f2 := call(t, srv, "GET", "/api/cars/testcar/files/ai.ini", nil); status != 200 || !strings.HasSuffix(f2["text"].(string), "; edited\n") {
		t.Fatal("file edit not saved")
	}
	if status, _ := call(t, srv, "GET", "/api/cars/..%2F..%2Fetc", nil); status != 400 {
		t.Fatalf("traversal status %d", status)
	}
	res, _ := http.Get(srv.URL + "/")
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !bytes.Contains(page, []byte("<html")) || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Fatal("index not served")
	}
	if res, _ := http.Get(srv.URL + "/../server.go"); res.StatusCode != 404 {
		t.Fatalf("static traversal %d", res.StatusCode)
	}
}

func TestSetupFlow(t *testing.T) {
	var changes []string
	srv, dir := setup(t, false, func(d string) { changes = append(changes, d) })
	if status, cfg := call(t, srv, "GET", "/api/config", nil); status != 200 || cfg["cars_dir"] != nil {
		t.Fatalf("config %v", cfg)
	}
	if status, e := call(t, srv, "GET", "/api/cars", nil); status != 409 || e["needs_setup"] != true {
		t.Fatalf("needs setup %d %v", status, e)
	}
	if status, _ := call(t, srv, "POST", "/api/config", map[string]any{"cars_dir": filepath.Join(dir, "missing")}); status != 400 || len(changes) != 0 {
		t.Fatalf("bad dir accepted: %d", status)
	}
	status, cfg := call(t, srv, "POST", "/api/config", map[string]any{"cars_dir": dir})
	if status != 200 || cfg["cars_dir"] != dir || len(changes) != 1 || changes[0] != dir {
		t.Fatalf("set dir %d %v %v", status, cfg, changes)
	}
	if _, cars := call(t, srv, "GET", "/api/cars", nil); cars["cars"].([]any)[0].(map[string]any)["id"] != "testcar" {
		t.Fatal("cars after setup")
	}
}

func TestVersionsAPI(t *testing.T) {
	srv, _ := setup(t, true, nil)
	status, out := call(t, srv, "POST", "/api/cars/testcar/versions", map[string]any{"name": "Stock", "note": "de fábrica"})
	if status != 200 || out["created"].(map[string]any)["name"] != "Stock" || len(out["versions"].([]any)) != 1 {
		t.Fatalf("create %d %v", status, out)
	}
	id := out["created"].(map[string]any)["id"].(string)
	if _, got := call(t, srv, "GET", "/api/cars/testcar/versions/"+id, nil); got["tuning"].(map[string]any)["car"].(map[string]any)["mass"].(float64) != 1100 {
		t.Fatalf("detail %v", got)
	}
	call(t, srv, "POST", "/api/cars/testcar/tuning", map[string]any{"tuning": map[string]any{"car": map[string]any{"mass": 950}}})
	status, car := call(t, srv, "POST", "/api/cars/testcar/versions/"+id+"/restore", nil)
	if status != 200 || car["tuning"].(map[string]any)["car"].(map[string]any)["mass"].(float64) != 1100 {
		t.Fatalf("restore %d %v", status, car["error"])
	}
	_, list := call(t, srv, "GET", "/api/cars/testcar/versions", nil)
	versions := list["versions"].([]any)
	if len(versions) != 2 || versions[0].(map[string]any)["auto"] != true || list["has_original"] != true {
		t.Fatalf("list %v", list)
	}
	if status, _ := call(t, srv, "POST", "/api/cars/testcar/restore", nil); status != 200 {
		t.Fatalf("restore original %d", status)
	}
	if _, list := call(t, srv, "GET", "/api/cars/testcar/versions", nil); list["versions"].([]any)[0].(map[string]any)["name"] != "Antes de restaurar «Original del juego»" {
		t.Fatalf("no automatic version before restoring the original: %v", list)
	}
	if status, _ := call(t, srv, "DELETE", "/api/cars/testcar/versions/"+id, nil); status != 200 {
		t.Fatalf("delete %d", status)
	}
	if status, e := call(t, srv, "GET", "/api/cars/testcar/versions/"+id, nil); status != 400 || !strings.Contains(e["error"].(string), "versión no encontrada") {
		t.Fatalf("deleted detail %d %v", status, e)
	}
	if status, _ := call(t, srv, "DELETE", "/api/cars/testcar/versions/..%2F..%2Fx", nil); status != 400 {
		t.Fatalf("traversal %d", status)
	}
	if status, e := call(t, srv, "POST", "/api/cars/testcar/versions", map[string]any{"name": strings.Repeat("x", 81)}); status != 400 || !strings.Contains(e["error"].(string), "demasiado largo") {
		t.Fatalf("long name %d %v", status, e)
	}
}

type fakeUpdater struct {
	status   updater.Status
	checkErr error
	applyErr error
}

func (f *fakeUpdater) Check(context.Context) (updater.Status, error) { return f.status, f.checkErr }
func (f *fakeUpdater) Apply(context.Context) (string, error)         { return "0.2.0", f.applyErr }

func TestUpdateAPI(t *testing.T) {
	restarted := make(chan struct{}, 1)
	fake := &fakeUpdater{status: updater.Status{Current: "0.1.0", Latest: "0.2.0", Available: true, CanApply: true}}
	app := NewApp(nil, nil)
	app.Updater = fake
	app.OnRestart = func() { restarted <- struct{}{} }
	srv := httptest.NewServer(Handler(app, os.DirFS("../../actuner/web")))
	defer srv.Close()

	if status, st := call(t, srv, "GET", "/api/update", nil); status != 200 || st["available"] != true || st["latest"] != "0.2.0" {
		t.Fatalf("check %d %v", status, st)
	}
	fake.checkErr = errors.New("sin conexión")
	if status, st := call(t, srv, "GET", "/api/update", nil); status != 200 || st["error"] != "sin conexión" {
		t.Fatalf("offline check %d %v", status, st)
	}
	status, out := call(t, srv, "POST", "/api/update", nil)
	if status != 200 || out["version"] != "0.2.0" || out["restarting"] != true {
		t.Fatalf("apply %d %v", status, out)
	}
	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("restart not requested")
	}
	fake.applyErr = &updater.Error{}
	if status, _ := call(t, srv, "POST", "/api/update", nil); status != 400 {
		t.Fatalf("failed apply status %d", status)
	}
	plain := httptest.NewServer(Handler(NewApp(nil, nil), os.DirFS("../../actuner/web")))
	defer plain.Close()
	if status, _ := call(t, plain, "GET", "/api/update", nil); status != 404 {
		t.Fatalf("no updater should be 404, got %d", status)
	}
}

func TestRejectsOtherOrigins(t *testing.T) {
	srv, _ := setup(t, true, nil)
	send := func(method, origin, site, host string) int {
		req, _ := http.NewRequest(method, srv.URL+"/api/cars/testcar/tuning", strings.NewReader(`{"tuning":{}}`))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		if host != "" {
			req.Host = host
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	self := srv.URL // http://127.0.0.1:port
	cases := []struct {
		name                       string
		method, origin, site, host string
		want                       int
	}{
		{"same origin", "POST", self, "same-origin", "", 200},
		{"no browser headers", "POST", "", "", "", 200},
		{"other site", "POST", "https://evil.example", "cross-site", "", 403},
		{"other origin only", "POST", "https://evil.example", "", "", 403},
		{"cross-site fetch metadata", "POST", "", "cross-site", "", 403},
		{"dns rebinding host", "GET", "", "", "evil.example", 403},
	}
	for _, c := range cases {
		if got := send(c.method, c.origin, c.site, c.host); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestBadgeRoute(t *testing.T) {
	srv, dir := setup(t, true, nil)
	if res, _ := http.Get(srv.URL + "/api/cars/testcar/badge"); res.StatusCode != 404 {
		t.Fatalf("missing badge: %d", res.StatusCode)
	}
	os.MkdirAll(filepath.Join(dir, "testcar", "ui"), 0o755)
	badge, _ := os.ReadFile("../../tests/fixtures/testcar/ui/badge.png")
	os.WriteFile(filepath.Join(dir, "testcar", "ui", "badge.png"), badge, 0o644)
	res, err := http.Get(srv.URL + "/api/cars/testcar/badge")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || !bytes.Equal(body, badge) {
		t.Fatalf("badge: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if res, _ := http.Get(srv.URL + "/api/cars/..%2F..%2Fx/badge"); res.StatusCode == 200 {
		t.Fatal("traversal served a file")
	}
}
