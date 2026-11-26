// Package updater checks GitHub Releases for a newer ACCarTuner.exe and
// replaces the running executable with it.
//
// Safety rules: only HTTPS downloads from this repository's release URLs are
// accepted, the file must match the SHA-256 published next to it in the same
// release, and it must look like a Windows executable. The swap renames the
// running exe to *.old (Windows allows renaming a running exe) so a failed
// update can be rolled back.
package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// AssetName is the executable attached to every release.
	AssetName = "ACCarTuner.exe"
	// ChecksumName holds "<sha256>  ACCarTuner.exe".
	ChecksumName = AssetName + ".sha256"
	maxExeSize   = 100 << 20
)

// Error is a user-facing update problem.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errf(format string, a ...any) error { return &Error{fmt.Sprintf(format, a...)} }

// Updater talks to one GitHub repository.
type Updater struct {
	Current  string // running version, e.g. "0.1.0"; "dev" disables updates
	Repo     string // "owner/name"
	APIBase  string // "https://api.github.com"
	Client   *http.Client
	Exe      string // path of the running executable
	Platform string // runtime.GOOS; updates only replace Windows executables
	// DownloadPrefix limits where assets may come from; empty means this
	// repository's release downloads on github.com.
	DownloadPrefix string

	mu      sync.Mutex
	pending *Release
	applyMu sync.Mutex // one download and swap at a time
}

// Release is the part of the GitHub release payload the app uses.
type Release struct {
	Tag    string  `json:"tag_name"`
	Name   string  `json:"name"`
	Notes  string  `json:"body"`
	URL    string  `json:"html_url"`
	Draft  bool    `json:"draft"`
	Pre    bool    `json:"prerelease"`
	Assets []Asset `json:"assets"`
}

// Asset is a file attached to a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Status is what the UI shows.
type Status struct {
	Current   string `json:"current"`
	Latest    string `json:"latest,omitempty"`
	Available bool   `json:"available"`
	CanApply  bool   `json:"can_apply"`
	Notes     string `json:"notes,omitempty"`
	URL       string `json:"url,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ParseVersion reads "v1.2.3" or "1.2.3" (anything after "-" or "+" is ignored).
func ParseVersion(s string) ([3]int, bool) {
	var v [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// Newer reports whether version a is greater than b.
func Newer(a, b string) bool {
	va, oka := ParseVersion(a)
	vb, okb := ParseVersion(b)
	if !oka || !okb {
		return false
	}
	for i := range va {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	return false
}

func (u *Updater) client() *http.Client {
	if u.Client != nil {
		return u.Client
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

func (u *Updater) get(ctx context.Context, url string) (*http.Response, error) {
	return u.fetch(ctx, url, "application/vnd.github+json")
}

func (u *Updater) download(ctx context.Context, url string) (*http.Response, error) {
	return u.fetch(ctx, url, "application/octet-stream")
}

func (u *Updater) fetch(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ACCarTuner/"+u.Current)
	req.Header.Set("Accept", accept)
	res, err := u.client().Do(req)
	if err != nil {
		return nil, errf("no se pudo conectar con GitHub: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, errf("GitHub respondió %d", res.StatusCode)
	}
	return res, nil
}

func (u *Updater) latest(ctx context.Context) (*Release, error) {
	res, err := u.get(ctx, strings.TrimRight(u.APIBase, "/")+"/repos/"+u.Repo+"/releases/latest")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var r Release
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&r); err != nil {
		return nil, errf("respuesta de GitHub no válida")
	}
	return &r, nil
}

// Check asks GitHub for the latest release.
func (u *Updater) Check(ctx context.Context) (Status, error) {
	st := Status{Current: u.Current}
	if _, ok := ParseVersion(u.Current); !ok {
		st.Reason = "es una versión de desarrollo; las actualizaciones solo funcionan en el .exe publicado"
		return st, nil
	}
	r, err := u.latest(ctx)
	if err != nil {
		return st, err
	}
	if r.Draft || r.Pre {
		return st, nil
	}
	st.Latest = strings.TrimPrefix(r.Tag, "v")
	st.URL = r.URL
	if !Newer(r.Tag, u.Current) {
		return st, nil
	}
	st.Available, st.Notes = true, r.Notes
	switch {
	case u.Platform != "windows":
		st.Reason = "la actualización automática solo está disponible en Windows"
	case u.asset(r, AssetName) == nil || u.asset(r, ChecksumName) == nil:
		st.Reason = "esta versión no incluye el ejecutable; descárgala desde GitHub"
	default:
		st.CanApply = true
		u.mu.Lock()
		u.pending = r
		u.mu.Unlock()
	}
	return st, nil
}

func (u *Updater) asset(r *Release, name string) *Asset {
	prefix := u.DownloadPrefix
	if prefix == "" {
		prefix = "https://github.com/" + u.Repo + "/releases/download/"
	}
	for i := range r.Assets {
		a := &r.Assets[i]
		if a.Name == name && strings.HasPrefix(a.URL, prefix) {
			return a
		}
	}
	return nil
}

// Apply downloads the release found by the last Check, verifies it and swaps
// it in place of the running executable. The caller restarts the app.
func (u *Updater) Apply(ctx context.Context) (string, error) {
	u.applyMu.Lock()
	defer u.applyMu.Unlock()
	u.mu.Lock()
	r := u.pending
	u.mu.Unlock()
	if r == nil {
		return "", errf("no hay ninguna actualización pendiente; busca actualizaciones primero")
	}
	exeAsset, sumAsset := u.asset(r, AssetName), u.asset(r, ChecksumName)
	if exeAsset == nil || sumAsset == nil {
		return "", errf("la versión %s no incluye el ejecutable", r.Tag)
	}
	if exeAsset.Size > maxExeSize {
		return "", errf("el ejecutable de la versión %s es demasiado grande", r.Tag)
	}
	want, err := u.checksum(ctx, sumAsset.URL)
	if err != nil {
		return "", err
	}

	dir := filepath.Dir(u.Exe)
	tmp, err := os.CreateTemp(dir, "ACCarTuner-*.new")
	if err != nil {
		return "", errf("no se puede escribir en %s. Descarga la nueva versión desde GitHub o mueve la app a otra carpeta", dir)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once renamed

	res, err := u.download(ctx, exeAsset.URL)
	if err != nil {
		tmp.Close()
		return "", err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(res.Body, maxExeSize+1))
	res.Body.Close()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", errf("la descarga se interrumpió: %v", err)
	}
	if n > maxExeSize {
		return "", errf("el ejecutable descargado es demasiado grande")
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return "", errf("el archivo descargado no coincide con su huella SHA-256; no se ha instalado")
	}
	if err := checkPE(tmpPath); err != nil {
		return "", err
	}
	if err := swap(u.Exe, tmpPath); err != nil {
		return "", err
	}
	u.mu.Lock()
	u.pending = nil // installed; a new Check is needed before another Apply
	u.mu.Unlock()
	return strings.TrimPrefix(r.Tag, "v"), nil
}

func (u *Updater) checksum(ctx context.Context, url string) (string, error) {
	res, err := u.download(ctx, url)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	line, _ := bufio.NewReader(io.LimitReader(res.Body, 4096)).ReadString('\n')
	fields := strings.Fields(line)
	if len(fields) == 0 || len(fields[0]) != 64 {
		return "", errf("el archivo %s no es válido", ChecksumName)
	}
	sum := strings.ToLower(fields[0])
	if _, err := hex.DecodeString(sum); err != nil {
		return "", errf("el archivo %s no es válido", ChecksumName)
	}
	return sum, nil
}

func checkPE(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(f, head); err != nil || string(head) != "MZ" {
		return errf("el archivo descargado no es un ejecutable de Windows")
	}
	return nil
}

// swap puts newPath in place of exe, keeping the old file as exe+".old" and
// restoring it if the final rename fails.
func swap(exe, newPath string) error {
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return errf("no se pudo reemplazar el ejecutable: %v", err)
	}
	if err := os.Rename(newPath, exe); err != nil {
		if rerr := os.Rename(old, exe); rerr != nil {
			return errors.Join(errf("no se pudo instalar la actualización: %v", err), rerr)
		}
		return errf("no se pudo instalar la actualización: %v", err)
	}
	return nil
}

// Cleanup removes the previous executable left by an update. It runs at
// start-up and retries for a few seconds, because the old process may still
// be exiting (Windows refuses to delete a running exe).
func Cleanup(exe string) {
	for i := 0; i < 20; i++ {
		err := os.Remove(exe + ".old")
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}
