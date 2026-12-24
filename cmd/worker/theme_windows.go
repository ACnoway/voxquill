package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"runtime"
	"time"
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

const (
	windowW = 914
	windowH = 592
	uiFont  = "Microsoft YaHei UI"
)

type input struct {
	*wui.EditLine
	label, hint string
}

type dashboard struct {
	*wui.PaintBox
	layout  *layout
	fields  []input
	name    *wui.EditLine
	status  node.Status
	started time.Time
	custom  bool
}

// Give both columns room to grow, keeping the form readable on wide screens.
func leftGain(dx int) int      { return min(360, dx/2) }
func rowShift(row, dy int) int { return row * min(32, dy/8) }
func (d *dashboard) form(c wui.Control, row int, stretch bool) {
	d.layout.rules[c] = func(dx, dy int) (int, int, int, int) {
		y := rowShift(row, dy)
		if stretch {
			return 0, y, leftGain(dx), 0
		}
		return leftGain(dx), y, 0, 0
	}
}

func newDashboard(win *wui.Window) *dashboard {
	d := &dashboard{PaintBox: wui.NewPaintBox(), status: node.Status{State: "未启动"}, layout: newLayout(win, nil, windowW, windowH, 1024, 664)}
	d.SetBounds(0, 0, windowW, windowH)
	d.layout.rules[d.PaintBox] = func(dx, dy int) (int, int, int, int) { return 0, 0, dx, dy }
	win.SetBackground(desk)
	mark, err := png.Decode(bytes.NewReader(markPNG))
	if err != nil {
		panic(err)
	}
	if icon, err := wui.NewIconFromImage(mark); err == nil {
		win.SetIcon(icon)
	}
	d.SetOnPaint(d.draw)
	return d
}

func (d *dashboard) draw(c *wui.Canvas) {
	dc := w32.HDC(c.Handle())
	px, units, font := d.layout.px, d.layout.units, d.layout.font
	width, height := units(c.Width()), units(c.Height())
	gain, dy := leftGain(max(0, width-windowW)), max(0, height-windowH)
	right := 550 + gain
	span := width - right - 24
	card := func(x, y, w, h, r int, fill, edge wui.Color) { box(dc, px(x), px(y), px(w), px(h), px(r), fill, edge) }
	text := func(x, y, w, size int, bold bool, value string, col wui.Color) {
		c.SetFont(font(size, bold))
		w32.SetBkMode(dc, w32.TRANSPARENT)
		w32.SetTextColor(dc, w32.COLORREF(col))
		rect := w32.RECT{Left: int32(px(x)), Top: int32(px(y)), Right: int32(px(x + w)), Bottom: int32(px(y + size + 10))}
		w32.DrawText(dc, value, &rect, w32.DT_SINGLELINE|w32.DT_END_ELLIPSIS|w32.DT_NOPREFIX)
	}
	c.FillRect(0, 0, c.Width(), c.Height(), desk)
	c.FillRect(0, 0, c.Width(), px(70), paper)
	c.Line(0, px(69), c.Width(), px(69), line)
	card(24, 15, 40, 40, 12, deep, deep)
	for i, h := range []int{10, 18, 26, 15, 8} {
		card(30+i*6, 35-h/2, 4, h, 2, paper, paper)
	}
	card(54, 24, 4, 4, 2, warm, warm)
	text(76, 18, 180, 22, true, "声笺  VoxQuill", deep)
	text(248, 25, 220, 14, false, "GPU 工作节点", muted)
	dot, halo, ink := rgb(0xde8445), rgb(0xffefde), rgb(0x925523)
	if d.status.Online {
		dot, halo, ink = rgb(0x219872), mint, green
	}
	card(width-134, 18, 110, 34, 17, halo, halo)
	card(width-118, 31, 8, 8, 4, dot, dot)
	text(width-100, 25, 75, 14, true, d.status.State, ink)

	card(24, 92, 506+gain, 476+dy, 16, paper, line)
	section := func(y int, n, title string) {
		card(48, y, 32, 27, 7, mint, mint)
		text(55, y+4, 25, 14, true, n, green)
		text(90, y, 116, 18, true, title, deep)
	}
	section(116, "01", "本地环境")
	hint := "模型库留空使用运行目录下的 models。可按模型单独指定路径。"
	if d.custom {
		hint = "已设置独立模型目录，优先于模型库。可在「模型管理」修改。"
	}
	text(48, 259+rowShift(2, dy), 458+gain, 14, false, hint, muted)
	divider := px(294 + rowShift(3, dy))
	c.Line(px(48), divider, px(506+gain), divider, line)
	section(315+rowShift(3, dy), "02", "连接主控")
	for _, field := range d.fields {
		x, y, w, h := field.Bounds()
		text(48, units(y), 78, 15, false, field.label, deep)
		border := rgb(0xd8ded7)
		if field.HasFocus() {
			border = rgb(0x46917c)
			box(dc, x-px(15), y-px(11), w+px(30), h+px(22), px(12), mint, mint)
		}
		box(dc, x-px(12), y-px(8), w+px(24), h+px(16), px(10), white, border)
	}

	// The bar counts completed segments. Loading and uploads have no time estimate.
	card(right, 92, span, 206, 16, deep, deep)
	x, w := right+24, span-48
	light := rgb(0xb5d7ca)
	name := d.name.Text()
	if name == "" {
		name = "尚未命名"
	}
	text(x, 112, 75, 14, false, "本机节点", light)
	text(x+80, 110, w-80, 16, true, name, white)
	c.Line(px(x), px(149), px(x+w), px(149), rgb(0x41675c))
	p := d.status
	phase, detail := p.Phase, p.Model
	if phase == "" {
		phase = p.State
		detail = "启动节点后，这里会显示任务进度"
		if p.Online {
			detail = "在线 · 暂无正在处理的任务"
		}
	}
	text(x, 165, w-105, 15, true, "任务进度", light)
	if p.Phase != "" {
		seconds := int(time.Since(d.started).Seconds())
		text(x+88, 165, w-88, 14, false, fmt.Sprintf("·  已用 %02d:%02d", seconds/60, seconds%60), light)
	}
	if p.Total > 0 {
		text(x+w-58, 195, 58, 17, true, fmt.Sprintf("%d%%", 100*p.Completed/p.Total), warm)
	}
	text(x, 193, w-60, 20, true, phase, white)
	track := rgb(0x41675c)
	card(x, 235, w, 8, 4, track, track)
	if p.Total > 0 {
		if p.Completed > 0 {
			card(x, 235, max(4, w*p.Completed/p.Total), 8, 4, warm, warm)
		}
		detail += fmt.Sprintf("   ·   已合成 %d / %d 段", p.Completed, p.Total)
	}
	text(x, 258, w, 14, false, detail, light)
	card(right, 318, span, 182+dy, 16, paper, line)
	text(x, 338, w, 18, true, "运行记录", deep)
	c.Line(px(x), px(375), px(x+w), px(375), line)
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
			px := d.layout.px
			if f.Enabled() && x >= px(48) && x < left+width+px(12) && y >= top-px(8) && y < top+height+px(8) {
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
	// A window timer refreshes elapsed time even during a long single segment.
	const clock = 1
	w32.SetTimer(w32.HWND(win.Handle()), clock, 1000, 0)
	win.SetOnMessage(func(_ uintptr, msg uint32, wp, lp uintptr) (bool, uintptr) {
		if msg == w32.WM_TIMER && wp == clock && d.status.Phase != "" {
			d.Paint()
			return true, 0
		}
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
	d.layout.bind()
	d.Paint()
}
