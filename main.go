// Command accartuner unpacks Assetto Corsa data.acd files and lets you tune
// car physics. On Windows it opens a native window (Edge WebView2); elsewhere,
// or with -browser, it serves the same UI to the default browser.
package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"

	"accartuner/internal/server"
	"accartuner/internal/store"
	"accartuner/internal/updater"
)

//go:embed actuner/web
var embedded embed.FS

const (
	appTitle = "AC Car Tuner"
	repo     = "alejandrorodm/ACCarTuner"
)

// version is set at build time: -ldflags "-X main.version=0.1.0".
var version = "dev"

type config struct {
	CarsDir string `json:"cars_dir,omitempty"`
}

func configPath() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "ACCarTuner", "config.json")
}

func loadConfig(path string) config {
	var c config
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &c)
	}
	return c
}

func saveConfig(path string, c config) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	raw, _ := json.MarshalIndent(c, "", "  ")
	_ = os.WriteFile(path, raw, 0o644)
}

// initialStore tries the -cars flag, then the remembered folder, then Steam.
func initialStore(flagDir string, c config) *store.Store {
	var candidates []string
	if flagDir != "" {
		candidates = append(candidates, flagDir)
	}
	if c.CarsDir != "" {
		candidates = append(candidates, c.CarsDir)
	}
	candidates = append(candidates, store.DefaultCarsDirs()...)
	for _, dir := range candidates {
		if s, err := store.New(dir); err == nil {
			return s
		}
	}
	return nil
}

func main() {
	carsFlag := flag.String("cars", "", "path to assettocorsa/content/cars")
	browser := flag.Bool("browser", runtime.GOOS != "windows", "use the default browser instead of a native window")
	port := flag.Int("port", -1, "port to listen on (default: 8765 in browser mode, any free port otherwise)")
	noBrowser := flag.Bool("no-browser", false, "in browser mode, do not open a browser tab")
	flag.Parse()

	web, err := fs.Sub(embedded, "actuner/web")
	if err != nil {
		fatal(err)
	}
	cfgPath := configPath()
	cfg := loadConfig(cfgPath)
	app := server.NewApp(initialStore(*carsFlag, cfg), func(dir string) {
		cfg.CarsDir = dir
		saveConfig(cfgPath, cfg)
	})

	exe, err := os.Executable()
	if err == nil {
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = resolved
		}
		go updater.Cleanup(exe) // leftover from a previous update; may wait for the old process
	}
	restart := make(chan struct{}, 1)
	app.Updater = &updater.Updater{
		Current: version, Repo: repo, APIBase: "https://api.github.com",
		Exe: exe, Platform: runtime.GOOS,
	}
	app.OnRestart = func() {
		select {
		case restart <- struct{}{}:
		default:
		}
	}

	p := *port
	if p < 0 {
		p = 0
		if *browser {
			p = 8765
		}
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
	if err != nil {
		fatal(fmt.Errorf("no se pudo abrir el puerto %d: %w", p, err))
	}
	srv := &http.Server{Handler: server.Handler(app, web)}
	go srv.Serve(ln)
	url := "http://" + ln.Addr().String() + "/"

	restarting := false
	if !*browser {
		var err error
		if restarting, err = runDesktop(url, restart); err != nil {
			fatal(err)
		}
	} else {
		fmt.Printf("Abre %s  (Ctrl+C para salir)\n", url)
		if !*noBrowser {
			openBrowser(url)
		}
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt)
		select {
		case <-stop:
		case <-restart:
			restarting = true
		}
	}
	srv.Close()
	if restarting {
		// The new executable is already in place; start it with the same flags.
		if err := exec.Command(exe, os.Args[1:]...).Start(); err != nil {
			fatal(fmt.Errorf("la actualización se instaló, pero no se pudo reiniciar: %w. Abre la app de nuevo", err))
		}
	}
}
