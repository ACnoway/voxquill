package main

import (
	"unsafe"

	"github.com/gonutz/w32/v2"
	"github.com/gonutz/wui/v2"
	"golang.org/x/sys/windows"
)

// Keep the UI thread in physical pixels. Older Windows versions can still
// opt out of bitmap stretching at the system scale.
func enableDPI() {
	user := windows.NewLazySystemDLL("user32.dll")
	perMonitor := user.NewProc("SetThreadDpiAwarenessContext")
	if perMonitor.Find() == nil {
		if old, _, _ := perMonitor.Call(^uintptr(3)); old != 0 {
			return
		} // PER_MONITOR_AWARE_V2
	}
	user.NewProc("SetProcessDPIAware").Call()
}

// All layout and drawing coordinates are in 96-DPI units. Never rescale a
// previous frame: dragging between monitors must not accumulate rounding.
type layout struct {
	win             *wui.Window
	dpi, minW, minH int
	setFonts        []func()
	rules           map[wui.Control]func(dx, dy int) (x, y, w, h int)
}

func (l *layout) px(n int) int    { return (n*l.dpi + 48) / 96 }
func (l *layout) units(n int) int { return (n*96 + l.dpi/2) / l.dpi }

func newLayout(win, parent *wui.Window, minW, minH, preferredW, preferredH int) *layout {
	var owner w32.HWND
	if parent != nil {
		owner = w32.HWND(parent.Handle())
	}
	var display w32.MONITORINFO
	w32.GetMonitorInfo(w32.MonitorFromWindow(owner, w32.MONITOR_DEFAULTTOPRIMARY), &display)
	area := display.RcWork
	dc := w32.GetDC(0)
	dpi := w32.GetDeviceCaps(dc, w32.LOGPIXELSX)
	w32.ReleaseDC(0, dc)
	getDPI := windows.NewLazySystemDLL("user32.dll").NewProc("GetDpiForWindow")
	if owner != 0 && getDPI.Find() == nil {
		if value, _, _ := getDPI.Call(uintptr(owner)); value > 0 {
			dpi = int(value)
		}
	}
	l := &layout{win: win, dpi: dpi, minW: minW, minH: minH, rules: make(map[wui.Control]func(int, int) (int, int, int, int))}
	win.SetResizable(true)
	win.SetHasMaxButton(true)
	win.SetInnerSize(minW, minH)
	frameW, frameH := win.Width()-minW, win.Height()-minH
	width, height := int(area.Width())-frameW, int(area.Height())-frameH
	if width > 0 && height > 0 {
		l.dpi = max(1, min(dpi, width*96/minW, height*96/minH))
	}
	win.SetInnerSize(max(l.px(minW), min(width, l.px(preferredW))), max(l.px(minH), min(height, l.px(preferredH))))
	x, y := int(area.Left)+(int(area.Width())-win.Width())/2, int(area.Top)+(int(area.Height())-win.Height())/2
	if parent != nil {
		x = parent.X() + (parent.Width()-win.Width())/2
		y = parent.Y() + (parent.Height()-win.Height())/2
	}
	win.SetPosition(max(int(area.Left), min(x, int(area.Right)-win.Width())), max(int(area.Top), min(y, int(area.Bottom)-win.Height())))
	return l
}

var fonts = map[wui.FontDesc]*wui.Font{}

func (l *layout) font(size int, bold bool) *wui.Font {
	key := wui.FontDesc{Name: uiFont, Height: -l.px(size), Bold: bold}
	if fonts[key] == nil {
		fonts[key], _ = wui.NewFont(key)
	}
	return fonts[key]
}

func (l *layout) style(c interface{ SetFont(*wui.Font) }, size int, bold bool) {
	l.setFonts = append(l.setFonts, func() { c.SetFont(l.font(size, bold)) })
}

// Controls are initially specified in logical coordinates. A rule supplies
// position and size deltas when the client grows beyond its minimum size.
func (l *layout) bind() {
	win := l.win
	var positions []func(int, int)

	for _, c := range win.Children() {
		x, y, w, h := c.Bounds()
		rule := l.rules[c]
		positions = append(positions, func(dx, dy int) {
			var left, top, width, height int
			if rule != nil {
				left, top, width, height = rule(dx, dy)
			}
			c.SetBounds(l.px(x+left), l.px(y+top), l.px(w+width), l.px(h+height))
		})
	}
	refreshFonts := func() {
		win.SetFont(l.font(15, false))
		for _, set := range l.setFonts {
			set()
		}
	}
	resize := func() {
		w, h := win.InnerSize()
		if w <= 0 || h <= 0 {
			return
		}
		dx, dy := max(0, l.units(w)-l.minW), max(0, l.units(h)-l.minH)
		for _, position := range positions {
			position(dx, dy)
		}
		win.Repaint()
		for _, c := range win.Children() {
			if canvas, ok := c.(*wui.PaintBox); ok {
				canvas.Paint()
			}
		}
	}
	// Copy only the documented fields of the native LPARAM structures. The
	// callback supplies an integer, not a Go pointer we can retain or cast.
	move := windows.NewLazySystemDLL("kernel32.dll").NewProc("RtlMoveMemory")
	base := win.OnMessage()
	win.SetOnMessage(func(hwnd uintptr, msg uint32, wp, lp uintptr) (bool, uintptr) {
		switch msg {
		case w32.WM_GETMINMAXINFO:
			// Windows owns this structure for the duration of the message.
			outer, inner := w32.GetWindowRect(w32.HWND(hwnd)), w32.GetClientRect(w32.HWND(hwnd))
			size := w32.POINT{X: int32(l.px(l.minW)) + outer.Width() - inner.Width(), Y: int32(l.px(l.minH)) + outer.Height() - inner.Height()}
			move.Call(lp+unsafe.Offsetof(w32.MINMAXINFO{}.PtMinTrackSize), uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(size))
			return true, 0
		case 0x02E0: // WM_DPICHANGED
			var r w32.RECT
			move.Call(uintptr(unsafe.Pointer(&r)), lp, unsafe.Sizeof(r))
			l.dpi = int(wp & 0xffff)
			refreshFonts()
			win.SetBounds(int(r.Left), int(r.Top), int(r.Width()), int(r.Height()))
			resize()
			return true, 0
		}
		return base(hwnd, msg, wp, lp)
	})
	win.SetOnResize(resize)
	refreshFonts()
	resize()
}
