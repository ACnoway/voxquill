package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"math"
	"runtime"
	"unsafe"

	"github.com/gonutz/w32/v2"
	"github.com/gonutz/wui/v2"
	"golang.org/x/sys/windows"

	"github.com/ACnoway/voxquill/internal/node"
)

// Rasterized from web/public/mark.svg with rsvg-convert -w 40 -h 40.
//
//go:embed mark.png
var markPNG []byte

// Keep the desktop palette in sync with web/src/style.css. GDI uses BGR.
func rgb(hex uint32) wui.Color {
	return wui.RGB(uint8(hex>>16), uint8(hex>>8), uint8(hex))
}

var (
	deep      = rgb(0x123e38)
	green     = rgb(0x116b58)
	muted     = rgb(0x65746f)
	line      = rgb(0xe1e5de)
	mint      = rgb(0xecf6f0)
	warm      = rgb(0xffc18c)
	paper     = rgb(0xfffefa)
	desk      = rgb(0xf3f3eb)
	white     = rgb(0xffffff)
	roundRect = windows.NewLazySystemDLL("gdi32.dll").NewProc("RoundRect")
)

func box(dc w32.HDC, x, y, width, height, radius int, fill, stroke wui.Color) {
	w32.SelectObject(dc, w32.GetStockObject(w32.DC_PEN))
	w32.SetDCPenColor(dc, w32.COLORREF(stroke))
	w32.SelectObject(dc, w32.GetStockObject(w32.DC_BRUSH))
	w32.SetDCBrushColor(dc, w32.COLORREF(fill))
	roundRect.Call(uintptr(dc), uintptr(x), uintptr(y), uintptr(x+width), uintptr(y+height), uintptr(2*radius), uintptr(2*radius))
}

func font(name string, size int, bold bool) *wui.Font {
	f, _ := wui.NewFont(wui.FontDesc{Name: name, Height: -size, Bold: bold})
	return f
}

const (
	windowW = 914
	windowH = 592
	uiFont  = "Microsoft YaHei UI"
)

// Render the studio's dark playback deck once. The waveform follows the same
// envelope as App.vue's cover; it is decorative, not an audio level meter.
func deckImage() *wui.Image {
	img := image.NewRGBA(image.Rect(0, 0, 340, 206))
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			r := math.Hypot(float64(x-300), float64(y+62))
			glow := max(0, 1-r/300)
			if r < 225 && math.Mod(r, 8) < 1 {
				glow += .18
			}
			t := float64(x+y) / 546
			a := min(1, max(0, 20.5-math.Hypot(float64(max(20-x, x-319, 0)), float64(max(20-y, y-185, 0)))))
			img.SetRGBA(x, y, color.RGBA{uint8((22 - 9*t + 40*glow) * a), uint8((77 - 27*t + 58*glow) * a), uint8((67 - 21*t + 40*glow) * a), uint8(255 * a)})
		}
	}
	return wui.NewImage(img)
}

type input struct {
	*wui.EditLine
	label, hint string
}

type dashboard struct {
	*wui.PaintBox
	fields []input
	name   *wui.EditLine
	status node.Status
	custom bool
}

func newDashboard(win *wui.Window) *dashboard {
	d := &dashboard{PaintBox: wui.NewPaintBox(), status: node.Status{State: "未启动"}}
	d.SetBounds(0, 0, windowW, windowH)
	win.SetBackground(desk)
	win.SetFont(font(uiFont, 14, false))
	mark, err := png.Decode(bytes.NewReader(markPNG))
	if err != nil {
		panic(err) // embedded build asset
	}
	if icon, err := wui.NewIconFromImage(mark); err == nil {
		win.SetIcon(icon)
	}
	logo, deck := wui.NewImage(mark), deckImage()
	brand, latin := font("SimSun", 24, true), font("Georgia", 17, true)
	heading, body, small := font(uiFont, 18, true), font(uiFont, 14, false), font(uiFont, 13, false)
	mono := font("Consolas", 14, true)
	d.SetOnPaint(func(c *wui.Canvas) {
		dc := w32.HDC(c.Handle())
		text := func(x, y int, f *wui.Font, value string, col wui.Color) {
			c.SetFont(f)
			c.TextOut(x, y, value, col)
		}
		c.FillRect(0, 0, windowW, windowH, desk)
		c.FillRect(0, 0, windowW, 70, paper)
		c.Line(0, 69, windowW, 69, line)
		c.DrawImage(logo, logo.Bounds(), 26, 15)
		text(76, 22, brand, "声笺", deep)
		text(133, 25, latin, "VoxQuill", deep)
		c.Line(232, 24, 232, 46, line)
		text(250, 26, small, "GPU 工作节点", muted)
		dot, halo, ink := rgb(0xde8445), rgb(0xffefde), rgb(0x925523)
		if d.status.Online {
			dot, halo, ink = rgb(0x219872), mint, green
		}
		c.FillEllipse(806, 27, 16, 16, halo)
		c.FillEllipse(810, 31, 8, 8, dot)
		text(832, 25, body, d.status.State, ink)

		box(dc, 24, 92, 506, 476, 20, paper, line)
		section := func(y int, n, title string) {
			box(dc, 48, y, 32, 27, 7, mint, mint)
			text(56, y+5, mono, n, green)
			text(90, y+1, heading, title, deep)
		}
		section(116, "01", "本地环境")
		hint := "模型库留空用运行目录下的 models；可在「模型管理」单独指定。"
		if d.custom {
			hint = "已设置独立模型目录，优先于模型库。可在「模型管理」修改。"
		}
		text(48, 259, small, hint, muted)
		c.Line(48, 294, 506, 294, line)
		section(315, "02", "连接主控")
		for _, field := range d.fields {
			x, y, w, h := field.Bounds()
			text(48, y, body, field.label, deep)
			border := rgb(0xd8ded7)
			if field.HasFocus() {
				border = rgb(0x46917c)
				box(dc, x-15, y-11, w+30, h+22, 12, mint, mint)
			}
			box(dc, x-12, y-8, w+24, h+16, 10, white, border)
		}

		c.DrawImage(deck, deck.Bounds(), 550, 92)
		text(574, 113, small, "本机节点", rgb(0xb5d7ca))
		c.SetFont(heading)
		name := d.name.Text()
		if name == "" {
			name = "尚未命名"
		}
		w32.SetBkMode(dc, w32.TRANSPARENT)
		w32.SetTextColor(dc, w32.COLORREF(white))
		w32.DrawText(dc, name, &w32.RECT{Left: 574, Top: 137, Right: 866, Bottom: 165}, w32.DT_SINGLELINE|w32.DT_END_ELLIPSIS|w32.DT_NOPREFIX)
		for i := 1; i <= 49; i++ {
			h := 4 + int(54*math.Abs(math.Cos(float64(i)*.16)*math.Sin(float64(i)*.58)))
			bar := rgb(0x9be2c0)
			if i <= 20 {
				bar = warm
			}
			box(dc, 574+(i-1)*6, 203-h/2, 4, h, 2, bar, bar)
		}
		c.Line(574, 249, 866, 249, rgb(0x41675c))
		text(574, 263, mono, "VOXQUILL  /  WORKER", rgb(0xb5d7ca))
		text(817, 261, small, "便携版", warm)
		box(dc, 550, 318, 340, 182, 20, paper, line)
		text(574, 338, heading, "运行记录", deep)
		c.Line(574, 375, 866, 375, line)
	})
	return d
}

func (d *dashboard) bind(win *wui.Window, log *wui.TextEdit) {
	// The canvas stays behind the native controls, including during redraws.
	bg := w32.HWND(d.Handle())
	w32.SetWindowLongPtr(bg, w32.GWL_STYLE, w32.GetWindowLongPtr(bg, w32.GWL_STYLE)|w32.WS_CLIPSIBLINGS)
	w32.SetWindowPos(bg, w32.HWND_BOTTOM, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_NOACTIVATE)
	borderless := func(h w32.HWND) {
		w32.SetWindowLongPtr(h, w32.GWL_EXSTYLE, w32.GetWindowLongPtr(h, w32.GWL_EXSTYLE)&^w32.WS_EX_CLIENTEDGE)
		w32.SetWindowPos(h, 0, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_NOZORDER|w32.SWP_FRAMECHANGED|w32.SWP_NOACTIVATE)
	}
	// Let the padded area and label focus the same native edit as its text.
	win.SetOnMouseDown(func(button wui.MouseButton, x, y int) {
		if button != wui.MouseButtonLeft {
			return
		}
		for _, f := range d.fields {
			left, top, width, height := f.Bounds()
			if f.Enabled() && x >= 48 && x < left+width+12 && y >= top-8 && y < top+height+8 {
				f.Focus()
				return
			}
		}
	})
	borderless(w32.HWND(log.Handle()))
	for _, field := range d.fields {
		h := w32.HWND(field.Handle())
		borderless(h)
		cue, _ := windows.UTF16PtrFromString(field.hint)
		w32.SendMessage(h, w32.EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(cue)))
		runtime.KeepAlive(cue)
	}
	win.SetOnMessage(func(_ uintptr, msg uint32, wp, lp uintptr) (bool, uintptr) {
		if msg == w32.WM_COMMAND && (wp>>16 == w32.EN_SETFOCUS || wp>>16 == w32.EN_KILLFOCUS) {
			d.Paint()
		}
		if msg == w32.WM_CTLCOLOREDIT || msg == w32.WM_CTLCOLORSTATIC {
			fill, ink := white, deep
			if lp == log.Handle() {
				fill, ink = paper, rgb(0x49645c)
			}
			dc := w32.HDC(wp)
			w32.SetTextColor(dc, w32.COLORREF(ink))
			w32.SetBkColor(dc, w32.COLORREF(fill))
			w32.SetDCBrushColor(dc, w32.COLORREF(fill))
			return true, uintptr(w32.GetStockObject(w32.DC_BRUSH))
		}
		return false, 0
	})
	d.Paint()
}
