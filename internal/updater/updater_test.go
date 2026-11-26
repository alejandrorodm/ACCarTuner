package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeGitHub struct {
	srv      *httptest.Server
	release  Release
	exe      []byte
	checksum string
	hits     map[string]int
}

func newFake(t *testing.T, tag string, exe []byte) *fakeGitHub {
	f := &fakeGitHub{exe: exe, hits: map[string]int{}}
	sum := sha256.Sum256(exe)
	f.checksum = hex.EncodeToString(sum[:]) + "  ACCarTuner.exe\n"
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits[r.URL.Path]++
		switch r.URL.Path {
		case "/repos/owner/app/releases/latest":
			json.NewEncoder(w).Encode(f.release)
		case "/dl/" + tag + "/ACCarTuner.exe":
			w.Write(f.exe)
		case "/dl/" + tag + "/ACCarTuner.exe.sha256":
			w.Write([]byte(f.checksum))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	f.release = Release{Tag: tag, Notes: "Novedades", URL: "https://github.com/owner/app/releases/tag/" + tag, Assets: []Asset{
		{Name: AssetName, URL: f.srv.URL + "/dl/" + tag + "/ACCarTuner.exe", Size: int64(len(exe))},
		{Name: ChecksumName, URL: f.srv.URL + "/dl/" + tag + "/ACCarTuner.exe.sha256"},
	}}
	return f
}

func (f *fakeGitHub) updater(t *testing.T, current string) (*Updater, string) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "ACCarTuner.exe")
	os.WriteFile(exe, []byte("MZ old build"), 0o755)
	return &Updater{Current: current, Repo: "owner/app", APIBase: f.srv.URL, Platform: "windows",
		Exe: exe, DownloadPrefix: f.srv.URL + "/dl/"}, exe
}

func TestVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"v0.2.0", "0.1.0", true}, {"0.1.0", "0.1.0", false}, {"v0.1.10", "0.1.9", true},
		{"v1.0.0", "0.9.9", true}, {"0.1.0", "0.2.0", false}, {"v0.2.0-beta", "0.1.0", true}, {"bad", "0.1.0", false}}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestCheckAndApply(t *testing.T) {
	f := newFake(t, "v0.2.0", []byte("MZ new build"))
	u, exe := f.updater(t, "0.1.0")
	st, err := u.Check(context.Background())
	if err != nil || !st.Available || !st.CanApply || st.Latest != "0.2.0" || st.Notes != "Novedades" {
		t.Fatalf("check %+v %v", st, err)
	}
	version, err := u.Apply(context.Background())
	if err != nil || version != "0.2.0" {
		t.Fatalf("apply %q %v", version, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "MZ new build" {
		t.Fatalf("exe not replaced: %q", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "MZ old build" {
		t.Fatal("old exe not kept")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "*.new")); len(leftovers) != 0 {
		t.Fatalf("temp files left: %v", leftovers)
	}
	if _, err := u.Apply(context.Background()); err == nil {
		t.Fatal("a second Apply must require a new Check")
	}
	if b, _ := os.ReadFile(exe); string(b) != "MZ new build" {
		t.Fatal("second Apply touched the installed exe")
	}
	Cleanup(exe)
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Fatal("cleanup did not remove the old exe")
	}
}

func TestNoUpdateWhenCurrentIsLatestOrDev(t *testing.T) {
	f := newFake(t, "v0.1.0", []byte("MZ"))
	u, _ := f.updater(t, "0.1.0")
	if st, _ := u.Check(context.Background()); st.Available {
		t.Fatal("same version reported as update")
	}
	if _, err := u.Apply(context.Background()); err == nil {
		t.Fatal("apply without pending update")
	}
	dev, _ := f.updater(t, "dev")
	st, _ := dev.Check(context.Background())
	if st.Available || !strings.Contains(st.Reason, "desarrollo") || f.hits["/repos/owner/app/releases/latest"] != 1 {
		t.Fatalf("dev build should not query GitHub: %+v %v", st, f.hits)
	}
}

func TestRejectsBadDownloads(t *testing.T) {
	cases := map[string]func(f *fakeGitHub){
		"checksum mismatch": func(f *fakeGitHub) { f.checksum = strings.Repeat("0", 64) + "  ACCarTuner.exe\n" },
		"bad checksum file": func(f *fakeGitHub) { f.checksum = "not a hash\n" },
		"not an exe": func(f *fakeGitHub) {
			f.exe = []byte("#!/bin/sh")
			s := sha256.Sum256(f.exe)
			f.checksum = hex.EncodeToString(s[:])
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, "v0.2.0", []byte("MZ new build"))
			mutate(f)
			u, exe := f.updater(t, "0.1.0")
			if _, err := u.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := u.Apply(context.Background()); err == nil {
				t.Fatal("bad download installed")
			}
			if b, _ := os.ReadFile(exe); string(b) != "MZ old build" {
				t.Fatal("exe modified after a rejected download")
			}
			if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "*.new")); len(leftovers) != 0 {
				t.Fatalf("temp files left: %v", leftovers)
			}
		})
	}
}

func TestAssetsFromOtherHostsAreIgnored(t *testing.T) {
	f := newFake(t, "v0.2.0", []byte("MZ new build"))
	f.release.Assets[0].URL = "https://evil.example/ACCarTuner.exe"
	u, _ := f.updater(t, "0.1.0")
	st, _ := u.Check(context.Background())
	if !st.Available || st.CanApply {
		t.Fatalf("foreign asset accepted: %+v", st)
	}
	if _, err := u.Apply(context.Background()); err == nil {
		t.Fatal("apply should fail")
	}
}

func TestOnlyWindowsCanApply(t *testing.T) {
	f := newFake(t, "v0.2.0", []byte("MZ new build"))
	u, _ := f.updater(t, "0.1.0")
	u.Platform = "linux"
	if st, _ := u.Check(context.Background()); !st.Available || st.CanApply {
		t.Fatalf("linux should only be told about the update: %+v", st)
	}
}

func TestDefaultPrefixIsThisRepository(t *testing.T) {
	u := &Updater{Repo: "alejandrorodm/ACCarTuner"}
	r := &Release{Assets: []Asset{
		{Name: AssetName, URL: "https://github.com/someone/else/releases/download/v1/ACCarTuner.exe"},
		{Name: ChecksumName, URL: "https://github.com/alejandrorodm/ACCarTuner/releases/download/v1/ACCarTuner.exe.sha256"},
	}}
	if u.asset(r, AssetName) != nil || u.asset(r, ChecksumName) == nil {
		t.Fatal("download prefix not enforced")
	}
}
