//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

var (
	user32  = syscall.NewLazyDLL("user32.dll")
	shell32 = syscall.NewLazyDLL("shell32.dll")
	ole32   = syscall.NewLazyDLL("ole32.dll")

	procMessageBoxW          = user32.NewProc("MessageBoxW")
	procSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
)

// appIconID is the RT_GROUP_ICON id set in winres/winres.json.
const appIconID = 1

const (
	mbIconError         = 0x10
	bifReturnOnlyFSDirs = 0x0001
	bifEditBox          = 0x0010
	bifNewDialogStyle   = 0x0040
	maxPath             = 260
)

type browseInfo struct {
	Owner        uintptr
	Root         uintptr
	DisplayName  *uint16
	Title        *uint16
	Flags        uint32
	CallbackFunc uintptr
	LParam       uintptr
	Image        int32
}

// runDesktop shows the window until it is closed or restart fires; it
// reports whether it closed for a restart.
func runDesktop(url string, restart <-chan struct{}) (bool, error) {
	dataPath := ""
	if cache, err := os.UserCacheDir(); err == nil {
		// Keep WebView2 data out of the exe folder, which may be read-only.
		dataPath = filepath.Join(cache, "ACCarTuner", "WebView2")
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title:  appTitle,
			Width:  1400,
			Height: 900,
			IconId: appIconID,
			Center: true,
		},
	})
	if w == nil {
		return false, errors.New("no se pudo abrir la ventana. Instala Microsoft Edge WebView2 Runtime desde " +
			"https://developer.microsoft.com/microsoft-edge/webview2/ y vuelve a abrir la app.")
	}
	defer w.Destroy()
	w.SetSize(960, 640, webview2.HintMin)
	hwnd := uintptr(w.Window())
	if err := w.Bind("pick_folder", func() (string, error) { return pickFolder(hwnd) }); err != nil {
		return false, err
	}
	restarting := false
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-restart:
			w.Dispatch(func() {
				restarting = true
				w.Terminate()
			})
		case <-done:
		}
	}()
	w.Navigate(url)
	w.Run()
	return restarting, nil
}

// pickFolder shows the Windows folder picker. It runs on the window thread,
// where WebView2 already initialised COM. Returns "" when cancelled.
func pickFolder(owner uintptr) (string, error) {
	title, _ := syscall.UTF16PtrFromString("Elige la carpeta content\\cars de Assetto Corsa")
	display := make([]uint16, maxPath)
	bi := browseInfo{
		Owner:       owner,
		DisplayName: &display[0],
		Title:       title,
		Flags:       bifReturnOnlyFSDirs | bifEditBox | bifNewDialogStyle,
	}
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", nil
	}
	defer procCoTaskMemFree.Call(pidl)
	buf := make([]uint16, maxPath)
	if ok, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&buf[0]))); ok == 0 {
		return "", errors.New("esa ubicación no es una carpeta del disco")
	}
	return syscall.UTF16ToString(buf), nil
}

func showError(msg string) {
	text, _ := syscall.UTF16PtrFromString(msg)
	caption, _ := syscall.UTF16PtrFromString(appTitle)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(caption)), mbIconError)
}

func openBrowser(url string) {
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

func fatal(err error) {
	showError(err.Error())
	os.Exit(1)
}
