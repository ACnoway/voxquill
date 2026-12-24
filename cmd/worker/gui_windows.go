package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gonutz/w32/v2"
	"github.com/gonutz/wui/v2"
	"golang.org/x/sys/windows"

	"github.com/ACnoway/voxquill/internal/node"
)

const title = "声笺 · VoxQuill Worker"

// Read the embedded revision, not the checkout next to a possibly older EXE.
func windowTitle() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && len(setting.Value) >= 7 {
				return title + " · " + setting.Value[:7]
			}
		}
	}
	return title
}

func desktop() bool {
	// Preserve unattended launches with the original environment contract.
	if len(os.Args) > 1 {
		if os.Args[1] != "--gui" {
			return false
		}
	} else if os.Getenv("VQ_SERVER") != "" && os.Getenv("VQ_WORKER_TOKEN") != "" {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	enableDPI()
	// The shell folder picker requires a single-threaded COM apartment.
	if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED) == nil {
		defer windows.CoUninitialize()
	}
	exe, err := os.Executable()
	if err == nil {
		err = showWindow(filepath.Dir(exe))
	}
	if err != nil {
		wui.MessageBoxError(title, err.Error())
	}
	return true
}

func showWindow(dir string) error {
	s, err := loadSettings(dir)
	if err != nil {
		return fmt.Errorf("无法读取 %s，请修复或移走配置后重新打开：%w", filepath.Join(dir, "worker.json"), err)
	}
	secret, decryptErr := s.tokenData(s.Protected, false)
	win := wui.NewWindow()
	win.SetTitle(windowTitle())
	d := newDashboard(win)
	d.custom = len(s.ModelDirs) > 0
	var inputs []interface{ SetEnabled(bool) }
	var styles []func()
	button := func(text string, x, y, w, h int, style buttonStyle) *wui.Button {
		b := wui.NewButton()
		b.SetBounds(x, y, w, h)
		b.SetText(text)
		win.Add(b)
		styles = append(styles, func() { styleButton(b.Handle(), style, d.layout) })
		return b
	}
	field := func(label, value, hint string, y, width, row int) *wui.EditLine {
		e := wui.NewEditLine()
		e.SetBounds(138, y+8, width-24, 22)
		e.SetText(value)
		win.Add(e)
		d.form(e, row, true)
		d.fields = append(d.fields, input{e, label, hint})
		inputs = append(inputs, e)
		return e
	}
	directory := func(text, value, prompt string, y, row int) *wui.EditLine {
		e := field(text, value, prompt, y, 290, row)
		browse := button("浏览", 426, y, 80, 38, browseButton)
		d.form(browse, row, false)
		browse.SetOnClick(func() {
			picker := wui.NewFolderSelectDialog()
			picker.SetTitle(prompt)
			if ok, path := picker.Execute(win); ok && path != "" {
				e.SetText(portable(dir, path))
			}
		})
		inputs = append(inputs, browse)
		return e
	}
	root := directory("运行目录", s.Root, "选择包含 envs、apps 的目录", 160, 1)
	models := directory("模型库", s.Models, "选择共享模型库或模型目录", 210, 2)
	server := field("主控地址", s.Server, "https://tts.example.com", 360, 380, 4)
	name := field("节点名称", s.Node, "与主控中的节点名称一致", 410, 380, 5)
	d.name = name
	token := field("节点令牌", string(secret), "粘贴「节点管理」签发的令牌", 460, 380, 6)
	token.SetIsPassword(true)
	remember := wui.NewCheckBox()
	remember.SetBounds(126, 514, 380, 30)
	d.layout.style(remember, 14, false)
	d.form(remember, 7, true)
	remember.SetText("记住令牌 · 仅限当前 Windows 用户解密")
	remember.SetChecked(len(secret) != 0)
	win.Add(remember)
	output := wui.NewTextEdit()
	output.SetBounds(574, 388, 292, 94)
	d.layout.style(output, 14, false)
	d.layout.rules[output] = func(dx, dy int) (int, int, int, int) { return leftGain(dx), 0, dx - leftGain(dx), dy }
	output.SetReadOnly(true)
	output.SetWordWrap(true)
	win.Add(output)
	var history []string

	report := func(text string) {
		history = append(history, time.Now().Format("15:04:05")+"   "+text)
		history = history[max(0, len(history)-50):]
		lines := strings.Join(history, "\r\n")
		output.SetText(lines)
		output.SetCursorPosition(len([]rune(lines)))
	}
	find := button("查找环境", 206, 112, 94, 34, checkButton)
	manage := button("模型管理", 309, 112, 94, 34, checkButton)
	check := button("检查模型", 412, 112, 94, 34, checkButton)
	for _, b := range []*wui.Button{find, manage, check} {
		d.form(b, 0, false)
	}
	inputs = append(inputs, find, manage)
	save := button("保存配置", 550, 520, 120, 48, saveButton)
	start := button("保存并启动", 682, 520, 208, 48, startButton)
	d.layout.style(start, 16, true)
	d.layout.rules[save] = func(dx, dy int) (int, int, int, int) { return leftGain(dx), dy, 0, 0 }
	d.layout.rules[start] = func(dx, dy int) (int, int, int, int) { return leftGain(dx), dy, dx - leftGain(dx), 0 }
	inputs = append(inputs, remember, check, save)
	win.Add(d.PaintBox)
	win.SetOnShow(func() {
		d.bind(win, output)
		for _, apply := range styles {
			apply()
		}
		styleButton(remember.Handle(), tokenSwitch, d.layout)
		// Never send a prefilled credential to an edited destination.
		clearToken := func() { token.SetText("") }
		server.SetOnTextChange(clearToken)
		name.SetOnTextChange(func() { clearToken(); d.Paint() })
		if decryptErr != nil {
			report("无法解密已保存的令牌，请重新输入。")
		} else {
			report("请先选择目录并检查模型。")
		}
	})
	read := func() settings {
		return settings{
			Root: strings.TrimSpace(root.Text()), ModelDirs: s.ModelDirs, Endpoint: s.Endpoint, Models: strings.TrimSpace(models.Text()),
			Server: strings.TrimSpace(server.Text()), Node: strings.TrimSpace(name.Text()),
		}
	}
	find.SetOnClick(func() {
		for path := dir; ; path = filepath.Dir(path) {
			if runtimeCandidate(path) {
				if wui.MessageBoxYesNo("查找运行环境", "仅使用可信目录，启动时将执行其中的 Python。\n使用以下运行目录？\n"+path) {
					root.SetText(portable(dir, path))
				}
				return
			}
			if filepath.Dir(path) == path {
				break
			}
		}
		wui.MessageBoxInfo(title, "程序目录及上级目录未找到运行环境，请浏览选择包含 envs 的目录。")
	})
	manage.SetOnClick(func() {
		if err := manageModels(win, dir, read(), func(paths map[string]string, endpoint string) {
			s.Endpoint = endpoint
			s.ModelDirs = paths
			d.custom = len(paths) > 0
			d.Paint()
			report("模型设置已应用，点击「保存配置」保留设置。")
		}); err != nil {
			wui.MessageBoxError(title, err.Error())
		}
	})
	check.SetOnClick(func() {
		cfg, err := read().localConfig(dir)
		if err != nil {
			wui.MessageBoxError(title, err.Error())
			return
		}
		items, err := cfg.InspectModels()
		if err != nil {
			wui.MessageBoxError(title, err.Error())
			return
		}
		text, count := modelReport(items)
		report(fmt.Sprintf("模型检查完成 · %d 种可用", count))
		wui.MessageBoxInfo("模型检查 · 运行环境与权重", text)
	})
	persist := func(s settings) error {
		if remember.Checked() {
			data, err := s.tokenData([]byte(strings.TrimSpace(token.Text())), true)
			if err != nil {
				return fmt.Errorf("令牌加密失败：%w", err)
			}
			s.Protected = data
		}
		return s.save(dir)
	}
	save.SetOnClick(func() {
		if err := persist(read()); err != nil {
			wui.MessageBoxError("保存失败", err.Error())
			return
		}
		report("配置已保存到程序旁的 worker.json")
	})
	start.SetOnClick(func() {
		s := read()
		cfg, err := s.localConfig(dir)
		if err != nil {
			wui.MessageBoxError(title, err.Error())
			return
		}
		cfg.Server, cfg.Name, cfg.Token = s.Server, s.Node, strings.TrimSpace(token.Text())
		if cfg.Server == "" || cfg.Name == "" || cfg.Token == "" {
			wui.MessageBoxWarning(title, "请填写主控地址、节点名称和节点令牌。")
			return
		}
		if err := persist(s); err != nil {
			wui.MessageBoxError("保存失败", err.Error())
			return
		}
		for _, c := range inputs {
			c.SetEnabled(false)
		}
		report("正在检查本地环境…")
		runSession(win, start, cfg, func(status node.Status) {
			if status.Phase != "" && d.status.Phase == "" {
				d.started = time.Now()
			}
			d.status = status
			d.Paint()
			if status.Message != "" {
				report(status.Message)
			}
		}, func() {
			for _, c := range inputs {
				c.SetEnabled(true)
			}
		})
	})
	return win.Show()
}

// Marshal reports to the window thread. Do not allow a new session or destroy
// the window until Run has released the model and cleaned up temporary audio.
func runSession(win *wui.Window, button *wui.Button, cfg node.Config, report func(node.Status), finished func()) {
	const update = w32.WM_APP + 1
	type event struct {
		status node.Status
		done   bool
	}
	events := make(chan event, 8)
	hwnd := w32.HWND(win.Handle())
	ctx, cancel := context.WithCancel(context.Background())
	closing := false
	start := button.OnClick()
	stop := func() {
		button.SetEnabled(false)
		button.SetText("正在停止…")
		cancel()
	}
	button.SetText("停止节点")
	button.SetOnClick(stop)
	win.SetOnCanClose(func() bool {
		closing = true
		stop()
		return false
	})
	base := win.OnMessage()
	win.SetOnMessage(func(h uintptr, msg uint32, wp, lp uintptr) (bool, uintptr) {
		if msg != update {
			return base(h, msg, wp, lp)
		}
		select {
		case e := <-events:
			report(e.status)
			if e.done {
				cancel()
				win.SetOnMessage(base)
				win.SetOnCanClose(nil)
				button.SetText("保存并启动")
				button.SetOnClick(start)
				button.SetEnabled(true)
				finished()
				if closing {
					win.Close()
				}
			}
		default:
		}
		return true, 0
	})
	go func() {
		send := func(e event) {
			events <- e
			w32.PostMessage(hwnd, update, 0, 0)
		}
		var last node.Status
		cfg.Status = func(status node.Status) {
			if status != last {
				send(event{status: status})
				last = status
			}
		}
		final := node.Status{State: "已停止", Message: "节点已停止"}
		if err := cfg.Run(ctx); errors.Is(err, node.ErrNoModels) {
			final = node.Status{State: "缺少模型", Message: "未找到可用模型。请点击「检查模型」确认环境和权重路径。"}
		} else if err != nil && !errors.Is(err, context.Canceled) {
			final = node.Status{State: "连接失败", Message: "启动或运行失败：" + err.Error()}
		}
		send(event{status: final, done: true})
	}()
}
