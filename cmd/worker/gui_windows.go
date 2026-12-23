package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gonutz/w32/v2"
	"github.com/gonutz/wui/v2"
	"golang.org/x/sys/windows"

	"github.com/ACnoway/voxquill/internal/node"
)

const title = "声笺 · VoxQuill Worker"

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
	win.SetTitle(title)
	win.SetResizable(false)
	win.SetHasMaxButton(false)
	win.SetInnerSize(660, 498)
	win.SetPosition(max(0, (w32.GetSystemMetrics(w32.SM_CXSCREEN)-win.Width())/2), max(0, (w32.GetSystemMetrics(w32.SM_CYSCREEN)-win.Height())/2))
	font, _ := wui.NewFont(wui.FontDesc{Name: "Microsoft YaHei UI", Height: -15})
	if font != nil {
		win.SetFont(font)
	}
	label := func(text string, y, width int) {
		l := wui.NewLabel()
		l.SetBounds(22, y, width, 28)
		l.SetText(text)
		win.Add(l)
	}
	button := func(text string, x, y, width int) *wui.Button {
		b := wui.NewButton()
		b.SetBounds(x, y, width, 32)
		b.SetText(text)
		win.Add(b)
		return b
	}
	var inputs []interface{ SetEnabled(bool) }
	field := func(text, value string, y, width int) *wui.EditLine {
		label(text, y, 94)
		e := wui.NewEditLine()
		e.SetBounds(120, y, width, 28)
		e.SetText(value)
		win.Add(e)
		inputs = append(inputs, e)
		return e
	}
	directory := func(text, value, prompt string, y int) *wui.EditLine {
		e := field(text, value, y, 424)
		browse := button("浏览…", 554, y-2, 84)
		browse.SetOnClick(func() {
			d := wui.NewFolderSelectDialog()
			d.SetTitle(prompt)
			if ok, path := d.Execute(win); ok && path != "" {
				e.SetText(portable(dir, path))
			}
		})
		inputs = append(inputs, browse)
		return e
	}
	label("01    本地环境    /    选择已有模型，不会下载或移动文件", 12, 615)
	root := directory("运行目录", s.Root, "选择包含 envs、apps 的运行目录", 52)
	models := directory("模型目录", s.Models, "选择包含 qwen3 或 index-tts 的模型目录", 94)
	label(`模型目录留空使用「运行目录\models」。相对路径从 EXE 所在文件夹算起。`, 129, 615)
	label("02    连接主控    /    使用「账号设置 → 节点管理」签发的凭据", 171, 615)
	server := field("主控地址", s.Server, 210, 518)
	name := field("节点名称", s.Node, 252, 518)
	token := field("节点令牌", string(secret), 294, 518)
	token.SetIsPassword(true)
	remember := wui.NewCheckBox()
	remember.SetBounds(120, 328, 514, 26)
	remember.SetText("在此电脑记住令牌（仅当前 Windows 用户可解密）")
	remember.SetChecked(len(secret) != 0)
	win.Add(remember)
	output := wui.NewTextEdit()
	output.SetBounds(22, 365, 616, 62)
	output.SetReadOnly(true)
	output.SetWordWrap(true)
	win.Add(output)
	var history []string
	report := func(text string) {
		history = append(history, time.Now().Format("15:04:05")+"   "+text)
		history = history[max(0, len(history)-3):]
		lines := strings.Join(history, "\r\n")
		output.SetText(lines)
		output.SetCursorPosition(len([]rune(lines)))
	}
	check := button("检查模型", 22, 445, 110)
	save := button("保存配置", 144, 445, 110)
	start := button("保存并启动", 484, 445, 154)
	inputs = append(inputs, remember, check, save)
	win.SetOnShow(func() {
		// Never send a prefilled credential to an edited destination.
		clearToken := func() { token.SetText("") }
		server.SetOnTextChange(clearToken)
		name.SetOnTextChange(clearToken)
		if decryptErr != nil {
			report("无法解密已保存的令牌，请重新输入。")
		} else {
			report("未启动。请选择运行目录和模型目录，检查模型后再连接。")
		}
	})
	read := func() settings {
		return settings{
			Root: strings.TrimSpace(root.Text()), Models: strings.TrimSpace(models.Text()),
			Server: strings.TrimSpace(server.Text()), Node: strings.TrimSpace(name.Text()),
		}
	}
	check.SetOnClick(func() {
		root, models, err := read().paths(dir)
		if err != nil {
			wui.MessageBoxError(title, err.Error())
			return
		}
		var lines []string
		for model, missing := range node.CheckModels(root, models) {
			if missing == "" {
				lines = append(lines, model+"：已找到")
			} else {
				lines = append(lines, model+"：缺少或无法访问 "+missing)
			}
		}
		slices.Sort(lines)
		wui.MessageBoxInfo("模型文件检查 · 只需一种可用", strings.Join(lines, "\n\n"))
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
		cfg := node.Config{Server: s.Server, Name: s.Node, Token: strings.TrimSpace(token.Text())}
		if cfg.Server == "" || cfg.Name == "" || cfg.Token == "" {
			wui.MessageBoxWarning(title, "请填写主控地址、节点名称和节点令牌。")
			return
		}
		root, models, err := s.paths(dir)
		if err == nil {
			err = persist(s)
		}
		if err != nil {
			wui.MessageBoxError("保存失败", err.Error())
			return
		}
		cfg.Root, cfg.ModelRoot = root, models
		for _, c := range inputs {
			c.SetEnabled(false)
		}
		report("正在检查本地环境…")
		runSession(win, start, cfg, report, func() {
			for _, c := range inputs {
				c.SetEnabled(true)
			}
		})
	})
	return win.Show()
}

// Marshal reports to the window thread. Do not allow a new session or destroy
// the window until Run has released the model and cleaned up temporary audio.
func runSession(win *wui.Window, button *wui.Button, cfg node.Config, report func(string), finished func()) {
	const update = w32.WM_APP + 1
	type event struct {
		text string
		done bool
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
	win.SetOnMessage(func(_ uintptr, msg uint32, _, _ uintptr) (bool, uintptr) {
		if msg != update {
			return false, 0
		}
		select {
		case e := <-events:
			report(e.text)
			if e.done {
				cancel()
				win.SetOnMessage(nil)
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
		var last string
		cfg.Status = func(text string) {
			if text != last {
				send(event{text: text})
				last = text
			}
		}
		text := "节点已停止"
		if err := cfg.Run(ctx); errors.Is(err, node.ErrNoModels) {
			text = "未找到可用模型。请点击「检查模型」确认环境和权重路径。"
		} else if err != nil && !errors.Is(err, context.Canceled) {
			text = "启动或运行失败：" + err.Error()
		}
		send(event{text: text, done: true})
	}()
}
