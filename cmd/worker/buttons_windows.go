package main

import (
	"syscall"
	"unsafe"

	"github.com/gonutz/w32/v2"
)

type buttonStyle int

const (
	browseButton buttonStyle = iota
	checkButton
	saveButton
	startButton
	tokenSwitch
)

// Retain the native BUTTON for focus, keyboard input, accessible name and
// click/check state. Only the paint and hover feedback are customized.
func styleButton(handle uintptr, style buttonStyle) {
	hover := false
	hand := w32.LoadCursor(0, w32.MakeIntResource(w32.IDC_HAND))
	proc := syscall.NewCallback(func(h w32.HWND, msg uint32, wp, lp, id, data uintptr) uintptr {
		switch msg {
		case w32.WM_PAINT:
			var ps w32.PAINTSTRUCT
			dc := w32.BeginPaint(h, &ps)
			drawButton(h, dc, style, hover)
			w32.EndPaint(h, &ps)
			return 0
		case w32.WM_PRINTCLIENT:
			drawButton(h, w32.HDC(wp), style, hover)
			return 0
		case w32.WM_ERASEBKGND:
			return 1
		case w32.WM_SETCURSOR:
			w32.SetCursor(hand)
			return 1
		case w32.WM_MOUSEMOVE:
			if !hover {
				hover = true
				t := w32.TRACKMOUSEEVENT{DwFlags: w32.TME_LEAVE, HwndTrack: h}
				t.CbSize = uint32(unsafe.Sizeof(t))
				w32.TrackMouseEvent(&t)
				w32.InvalidateRect(h, nil, false)
			}
		case w32.WM_MOUSELEAVE:
			hover = false
			w32.InvalidateRect(h, nil, false)
		case w32.WM_SETFOCUS, w32.WM_KILLFOCUS, w32.WM_ENABLE, w32.BM_SETCHECK, w32.BM_SETSTATE, w32.WM_SETTEXT:
			w32.InvalidateRect(h, nil, false)
		}
		return w32.DefSubclassProc(h, msg, wp, lp)
	})
	w32.SetWindowSubclass(w32.HWND(handle), proc, 0, 0)
	w32.InvalidateRect(w32.HWND(handle), nil, false)
}

func drawButton(h w32.HWND, dc w32.HDC, style buttonStyle, hover bool) {
	r := w32.GetClientRect(h)
	w, height := int(r.Right), int(r.Bottom)
	bg, fill, stroke, ink := paper, paper, rgb(0xbfd0c8), deep
	if style == startButton || style == saveButton {
		bg = desk
	}
	if style == browseButton {
		fill, stroke, ink = mint, mint, green
	}
	if hover {
		fill, stroke, ink = rgb(0xe0efe6), green, green
	}
	if style == startButton {
		fill = green
		if hover {
			fill = rgb(0x0d5949)
		}
		stroke, ink = fill, white
	}
	enabled := w32.IsWindowEnabled(h)
	if !enabled {
		fill, stroke, ink = rgb(0xf1f3ed), line, muted
	}
	if w32.GetFocus() == h {
		stroke = rgb(0xc16c35)
	}
	box(dc, 0, 0, w, height, 0, bg, bg)
	if style == tokenSwitch {
		fill, ink = rgb(0xcbd4cb), muted
		x := 3
		if w32.SendMessage(h, w32.BM_GETCHECK, 0, 0) != 0 {
			x, fill = 17, green
		}
		if !enabled {
			fill = rgb(0xb1c5bb)
		}
		if w32.GetFocus() != h {
			stroke = fill
		}
		box(dc, 0, height/2-10, 34, 20, 10, fill, stroke)
		box(dc, x, height/2-7, 14, 14, 7, white, white)
		r.Left = 44
	} else {
		box(dc, 0, 0, w, height, 9, fill, stroke)
		if w32.SendMessage(h, w32.BM_GETSTATE, 0, 0)&w32.BST_PUSHED != 0 {
			r.Top += 2
		}
	}
	w32.SelectObject(dc, w32.HGDIOBJ(w32.SendMessage(h, w32.WM_GETFONT, 0, 0)))
	w32.SetBkMode(dc, w32.TRANSPARENT)
	w32.SetTextColor(dc, w32.COLORREF(ink))
	flags := uint(w32.DT_SINGLELINE | w32.DT_VCENTER | w32.DT_NOPREFIX)
	if style != tokenSwitch {
		flags |= w32.DT_CENTER
	}
	text := w32.GetWindowText(h)
	if style == browseButton {
		// A folder tab and an outlined pocket, like the studio's line icons.
		box(dc, 14, 13, 8, 6, 2, fill, ink)
		box(dc, 14, 15, 16, 11, 2, fill, ink)
		r.Left = 22
	}
	if style == startButton && enabled {
		if text == "保存并启动" {
			w32.SetDCBrushColor(dc, w32.COLORREF(ink))
			w32.SetDCPenColor(dc, w32.COLORREF(ink))
			w32.Polygon(dc, []w32.POINT{{X: 56, Y: 17}, {X: 67, Y: 24}, {X: 56, Y: 31}})
		} else {
			box(dc, 63, 18, 12, 12, 3, ink, ink)
		}
		r.Left = 21
	}
	w32.DrawText(dc, text, r, flags)
}
