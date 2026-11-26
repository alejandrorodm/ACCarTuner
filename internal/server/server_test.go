package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"accartuner/internal/store"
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
