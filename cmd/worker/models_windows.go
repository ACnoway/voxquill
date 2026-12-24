package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gonutz/w32/v2"
	"github.com/gonutz/wui/v2"

	"github.com/ACnoway/voxquill/internal/node"
)

func runtimeCandidate(dir string) bool {
	for _, env := range []string{"qwen3", "index-tts"} {
		if info, err := os.Stat(filepath.Join(dir, "envs", env, "Scripts", "python.exe")); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func manageModels(parent *wui.Window, dir string, s settings, apply func(map[string]string, string)) error {
	win := wui.NewWindow()
	win.SetTitle("模型管理 · VoxQuill")
	layout := newLayout(win, parent, 818, 554, 930, 600)
	// Share additional height between model rows; keep the actions at the bottom.
	row := func(c wui.Control, index int, stretch bool) {
		layout.rules[c] = func(dx, dy int) (int, int, int, int) {
			y := dy * index / 5
			if stretch {
				return 0, y, dx, 0
			}
			return dx, y, 0, 0
		}
	}
	win.SetBackground(desk)
	win.SetOnMessage(func(_ uintptr, msg uint32, wp, _ uintptr) (bool, uintptr) {
		if msg != w32.WM_CTLCOLORSTATIC {
			return false, 0
		}
		dc := w32.HDC(wp)
		w32.SetTextColor(dc, w32.COLORREF(deep))
		w32.SetBkColor(dc, w32.COLORREF(desk))
		w32.SetDCBrushColor(dc, w32.COLORREF(desk))
		return true, uintptr(w32.GetStockObject(w32.DC_BRUSH))
	})
	label := func(text string, x, y, width int) *wui.Label {
		l := wui.NewLabel()
		l.SetBounds(x, y, width, 24)
		l.SetText(text)
		win.Add(l)
		return l
	}
	button := func(text string, x, y, width int) *wui.Button {
		b := wui.NewButton()
		b.SetBounds(x, y, width, 32)
		b.SetText(text)
		win.Add(b)
		return b
	}
	layout.style(label("共享模型目录", 24, 16, 200), 18, true)
	label("留空自动查找，或指定含配置和权重的目录。清空后点「刷新」恢复自动。下载无需 Python 或令牌。", 24, 48, 775)
	layout.rules[label("下载源", 24, 374, 108)] = func(dx, dy int) (int, int, int, int) { return 0, dy, 0, 0 }
	endpoint := wui.NewEditLine()
	endpoint.SetBounds(138, 370, 476, 28)
	endpoint.SetText(s.Endpoint)
	win.Add(endpoint)
	mirror := button("HF 镜像", 624, 368, 80)
	mirror.SetOnClick(func() { endpoint.SetText("https://hf-mirror.com") })
	official := button("官方", 714, 368, 80)
	official.SetOnClick(func() { endpoint.SetText("") })
	status := label("", 24, 422, 770)
	bar := wui.NewProgressBar()
	bar.SetBounds(24, 454, 770, 12)
	win.Add(bar)
	refresh := button("刷新", 24, 496, 92)
	stop := button("取消下载", 548, 496, 106)
	stop.SetEnabled(false)
	save := button("应用设置", 664, 496, 130)
	for _, c := range []wui.Control{endpoint, status, bar} {
		row(c, 5, true)
	}
	for _, c := range []wui.Control{stop, save, mirror, official} {
		row(c, 5, false)
	}
	layout.rules[refresh] = func(dx, dy int) (int, int, int, int) { return 0, dy, 0, 0 }
	controls := []interface{ SetEnabled(bool) }{refresh, save, endpoint, mirror, official}
	edits := make(map[string]*wui.EditLine)
	labels := make(map[string]*wui.Label)
	read := func() map[string]string {
		paths := make(map[string]string)
		for name, e := range edits {
			if path := strings.TrimSpace(e.Text()); path != "" {
				paths[name] = path
			}
		}
		return paths
	}
	inspect := func() ([]node.ModelStatus, error) {
		cfg, err := s.localConfig(dir)
		if err != nil {
			return nil, err
		}
		return cfg.InspectModels()
	}
	update := func() []node.ModelStatus {
		s.Endpoint = strings.TrimSpace(endpoint.Text())
		if _, err := node.ModelEndpoint(s.Endpoint); err != nil {
			wui.MessageBoxError("下载源无效", err.Error())
			return nil
		}
		s.ModelDirs = read()
		items, err := inspect()
		if err != nil {
			wui.MessageBoxError("目录无效", err.Error())
			return nil
		}
		for _, m := range items {
			state := "权重已找到"
			if m.WeightProblem != "" {
				state = m.WeightProblem
			}
			labels[m.Name].SetText(state + "  ·  " + portable(dir, m.Dir))
		}
		return items
	}
	refresh.SetOnClick(func() { update() })
	save.SetOnClick(func() {
		if update() != nil {
			apply(s.ModelDirs, s.Endpoint)
			win.Close()
		}
	})
	items, err := inspect()
	if err != nil {
		return err
	}
	for i, m := range items {
		y := 88 + 70*i
		title := label(m.Name, 24, y+4, 108)
		e := wui.NewEditLine()
		e.SetBounds(138, y+2, 476, 28)
		e.SetText(s.ModelDirs[m.Name])
		win.Add(e)
		edits[m.Name] = e
		line := label("", 138, y+34, 656)
		labels[m.Name] = line
		e.SetOnTextChange(func() { line.SetText("目录已修改，点击「刷新」检查") })
		browse := button("浏览", 624, y, 80)
		browse.SetOnClick(func() {
			picker := wui.NewFolderSelectDialog()
			picker.SetTitle("选择 " + m.Name + " 的权重目录或空目录")
			if ok, path := picker.Execute(win); ok && path != "" {
				e.SetText(portable(dir, path))
				update()
			}
		})
		download := button("下载", 714, y, 80)
		for _, c := range []wui.Control{e, line} {
			row(c, i+1, true)
		}
		layout.rules[title] = func(dx, dy int) (int, int, int, int) { return 0, dy * (i + 1) / 5, 0, 0 }
		for _, c := range []wui.Control{browse, download} {
			row(c, i+1, false)
		}
		controls = append(controls, e, browse, download)
		download.SetOnClick(func() {
			current := update()
			if current == nil {
				return
			}
			model := current[i]
			size := "约 4.6 GB"
			if model.Name == "IndexTTS" {
				size = "含 BigVGAN、CAMPPlus 和 W2V-BERT，约 8.3 GB"
			}
			base, _ := node.ModelEndpoint(s.Endpoint)
			prompt := fmt.Sprintf("从 %s 下载 %s（%s）到：\n%s\n\n仅使用可信源。请确认模型许可和可用空间。只补缺失文件，不覆盖已有文件，不安装 Python 或 CUDA。", base, model.Repo, size, model.Dir)
			if !wui.MessageBoxYesNo("确认下载 · "+model.Name, prompt) {
				return
			}
			for _, c := range controls {
				c.SetEnabled(false)
			}
			status.SetText("正在获取文件清单…")
			bar.SetValue(0)
			runDownload(win, stop, model, base, func(p node.DownloadProgress) {
				status.SetText(progressText(p))
				bar.SetValue(float64(p.Done) / float64(p.Total))
			}, func(err error) {
				for _, c := range controls {
					c.SetEnabled(true)
				}
				update()
				switch {
				case err == nil:
					status.SetText(model.Name + " 权重已就绪。请应用设置，回主窗口保存配置并检查运行环境。")
				case errors.Is(err, context.Canceled):
					status.SetText("已取消，已完成的文件保留。")
				default:
					status.SetText("下载失败，已完成的文件保留。")
					wui.MessageBoxError("下载失败", err.Error())
				}
			})
		})
	}
	win.SetOnShow(func() {
		layout.bind()
		for _, l := range labels {
			h := w32.HWND(l.Handle())
			w32.SetWindowLongPtr(h, w32.GWL_STYLE, w32.GetWindowLongPtr(h, w32.GWL_STYLE)|w32.SS_NOPREFIX|w32.SS_PATHELLIPSIS)
		}
		update()
		status.SetText("留空使用 Hugging Face 官方站；可填写可信的 HF 兼容 HTTPS 地址。HF 镜像为第三方服务。")
	})
	return win.ShowModal()
}

// Keep all native controls on the window thread. A close request waits for
// cancellation and temporary-file cleanup, just like stopping a worker.
func runDownload(win *wui.Window, stop *wui.Button, model node.ModelStatus, endpoint string, progress func(node.DownloadProgress), done func(error)) {
	const update = w32.WM_APP + 2
	hwnd := w32.HWND(win.Handle())
	ctx, cancel := context.WithCancel(context.Background())
	closing := false
	stop.SetEnabled(true)
	stop.SetOnClick(func() { stop.SetEnabled(false); cancel() })
	win.SetOnCanClose(func() bool { closing = true; cancel(); return false })
	events := make(chan func(), 4)
	base := win.OnMessage()
	win.SetOnMessage(func(h uintptr, msg uint32, wp, lp uintptr) (bool, uintptr) {
		if msg != update {
			return base(h, msg, wp, lp)
		}
		select {
		case event := <-events:
			event()
		default:
		}
		return true, 0
	})
	post := func(f func()) {
		events <- f
		w32.PostMessage(hwnd, update, 0, 0)
	}
	go func() {
		err := model.Download(ctx, endpoint, func(p node.DownloadProgress) { post(func() { progress(p) }) })
		post(func() {
			cancel()
			stop.SetEnabled(false)
			win.SetOnCanClose(nil)
			win.SetOnMessage(base)
			if closing {
				win.Close()
				return
			}
			done(err)
		})
	}()
}
