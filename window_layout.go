package main

// rect is a screen rectangle in pixels (right and bottom exclusive).
type rect struct{ Left, Top, Right, Bottom int }

// placement is where the main window opens.
type placement struct {
	X, Y, W, H int
	Maximize   bool
}

const (
	preferredW = 1400
	preferredH = 900
	minW       = 960
	minH       = 640
	maxShare   = 0.92 // never cover more than this share of the work area
)

// fitWindow sizes and centres the window inside a monitor's work area (the
// screen minus the taskbar). On work areas too small for the minimum size it
// asks for a maximised window instead of overflowing the screen.
func fitWindow(work rect) placement {
	ww, wh := work.Right-work.Left, work.Bottom-work.Top
	if ww < minW || wh < minH {
		return placement{X: work.Left, Y: work.Top, W: max(ww, 1), H: max(wh, 1), Maximize: true}
	}
	w := min(preferredW, int(float64(ww)*maxShare))
	h := min(preferredH, int(float64(wh)*maxShare))
	w, h = max(w, minW), max(h, minH)
	return placement{X: work.Left + (ww-w)/2, Y: work.Top + (wh-h)/2, W: w, H: h}
}
