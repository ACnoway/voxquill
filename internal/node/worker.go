// Package node runs a single outbound-only VoxQuill worker.
package node

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ACnoway/voxquill/internal/protocol"
)

var (
	nodeName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	jobID    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
)

// Config is one worker session. The GUI passes settings directly, without
// mutating the process environment or passing credentials to Python.
type Config struct {
	Server, Token, Name string
	Root, ModelRoot     string
	ModelDirs           map[string]string
	Mock, Once          bool
	Status              func(Status)
}

// Status is local UI feedback, independent of lease progress sent to the server.
type Status struct {
	State, Message   string
	Online           bool
	Model, Phase     string
	Completed, Total int
}

type worker struct {
	client *http.Client
	server string
	token  string
	claim  protocol.Claim
	engine *engine
	once   bool
	status func(Status)
}

func serverURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("invalid VQ_SERVER")
	}
	loopback := net.ParseIP(u.Hostname()).IsLoopback() || strings.EqualFold(u.Hostname(), "localhost")
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New("VQ_SERVER requires HTTPS or loopback HTTP")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func validToken(s string) bool {
	return len(s) > 0 && len(s) <= 8192 && strings.IndexFunc(s, func(r rune) bool {
		return r < 33 || r > 126
	}) < 0
}

// LocalConfig reads only local settings, without server credentials.
func LocalConfig() Config {
	cfg := Config{Root: os.Getenv("VQ_ROOT"), ModelRoot: os.Getenv("VQ_MODELS"), ModelDirs: make(map[string]string)}
	for _, s := range catalog {
		cfg.ModelDirs[s.name] = os.Getenv("VQ_MODEL_" + strings.ToUpper(s.name))
	}
	return cfg
}

func envConfig() Config {
	cfg := LocalConfig()
	cfg.Server, cfg.Token, cfg.Name = os.Getenv("VQ_SERVER"), os.Getenv("VQ_WORKER_TOKEN"), os.Getenv("VQ_NODE")
	cfg.Mock, cfg.Once = os.Getenv("VQ_MOCK") == "1", os.Getenv("VQ_ONCE") == "1"
	return cfg
}

func (cfg Config) newWorker() (*worker, error) {
	server, err := serverURL(cfg.Server)
	if err != nil {
		return nil, err
	}
	if !validToken(cfg.Token) {
		return nil, errors.New("missing or invalid VQ_WORKER_TOKEN")
	}
	if cfg.Name == "" {
		cfg.Name = "home-pc"
	}
	if !nodeName.MatchString(cfg.Name) {
		return nil, errors.New("invalid VQ_NODE")
	}
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, errors.New("invalid VQ_ROOT")
	}
	e, err := newEngine(root, cfg)
	if err != nil {
		return nil, err
	}
	return &worker{
		// Never replay the bearer token, lease or audio across redirects.
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		server: server, token: cfg.Token, engine: e,
		claim: protocol.Claim{Node: cfg.Name, Models: e.models},
		once:  cfg.Once, status: cfg.Status,
	}, nil
}

// Run reads node settings from the environment and processes one lease at a time.
func Run(ctx context.Context) error {
	return envConfig().Run(ctx)
}

// Run processes leases until cancellation or a permanent error.
func (cfg Config) Run(ctx context.Context) error {
	w, err := cfg.newWorker()
	if err != nil {
		return err
	}
	defer w.client.CloseIdleConnections()
	defer w.engine.release()
	if w.engine.mock {
		log.Print("smoke test mode: returning synthetic tones, not speech")
	}
	log.Printf("worker %s ready: %v", w.claim.Node, w.claim.Models)
	status := cfg.Status
	if status == nil {
		status = func(Status) {}
	}
	status(Status{State: "正在连接", Message: "已识别模型 · " + strings.Join(w.claim.Models, " / ")})
	for ctx.Err() == nil {
		w.engine.expire()
		started := time.Now()
		task, err := w.next(ctx)
		if ctx.Err() != nil {
			break
		}
		if err != nil && !errors.Is(err, errTransient) {
			return err
		}
		if task == nil {
			if err != nil {
				log.Print("claim temporarily unavailable")
				status(Status{State: "正在重试", Message: "暂时无法连接主控，正在重试…"})
			} else {
				status(Status{State: "等待任务", Message: "在线，等待任务", Online: true})
			}
			wait(ctx, 3*time.Second)
			continue
		}
		err = w.process(ctx, task, started)
		if ctx.Err() != nil {
			break
		}
		if w.once {
			return err
		}
		if err != nil {
			log.Print(err)
			status(Status{State: "任务中断", Message: "任务未完成：" + err.Error()})
		} else {
			status(Status{State: "任务完成", Message: "任务已上传", Online: true})
		}
	}
	return nil
}

func wait(ctx context.Context, delay time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(delay):
	}
}

// Keep the scheduler's stage strings stable. A segment counts only after
// inference and appending its WAV have succeeded, not when it starts.
type taskStage struct {
	name           string
	current, total int
}

func (s taskStage) wire() string {
	if s.current > 0 {
		return fmt.Sprintf("synthesizing %d/%d", s.current, s.total)
	}
	return s.name
}

func (s taskStage) local(model string) Status {
	p := Status{State: "处理中", Online: true, Model: model, Total: s.total}
	switch s.name {
	case "reference":
		p.Phase = "下载参考音频"
	case "loading":
		p.Phase = "加载模型"
	case "preparing voice":
		p.Phase = "处理参考音频"
	case "synthesizing":
		p.Phase = fmt.Sprintf("正在合成 · %d/%d", s.current, s.total)
		p.Completed = s.current - 1
	case "uploading":
		p.Phase = "上传结果"
		p.Completed = s.total
	default:
		p.Phase = "准备任务"
	}
	if s.current <= 1 {
		p.Message = model + " · " + p.Phase
	}
	return p
}

// A blocked model or upload must never prevent renewal. Count from the start
// of each successful request, leaving headroom before the 90-second expiry.
func (w *worker) renew(ctx context.Context, cancel context.CancelFunc, t *protocol.Task, stage *atomic.Value, last time.Time) {
	tick := time.NewTicker(12 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			started := time.Now()
			p := protocol.Progress{Stage: stage.Load().(string)}
			err := w.post(ctx, t, "heartbeat", p)
			if err == nil {
				last = started
			} else if !errors.Is(err, errTransient) || time.Since(last) >= 65*time.Second {
				cancel()
				return
			}
		}
	}
}

func (w *worker) process(parent context.Context, t *protocol.Task, started time.Time) error {
	ctx, cancel := context.WithCancel(parent)
	var stage atomic.Value
	model := "模型"
	for _, name := range w.claim.Models {
		if name == t.Request.Model {
			model = name
			break
		}
	}
	progress := func(s taskStage) {
		stage.Store(s.wire())
		if w.status != nil {
			w.status(s.local(model))
		}
	}
	progress(taskStage{name: "preparing"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.renew(ctx, cancel, t, &stage, started)
	}()
	defer func() {
		cancel()
		<-done
	}()

	// Only fixed diagnostic categories cross the wire. Never forward Python
	// output, local I/O errors, URLs, private inputs or credentials.
	err := w.runTask(ctx, t, progress)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil || errors.Is(err, errLost) {
		return errLost
	}
	failedAt := stage.Load().(string)
	stage.Store("failed")
	report := w.post(ctx, t, "fail", protocol.Failure{Error: err.Error()})
	if failure, ok := err.(synthesisFailure); ok {
		err = failure.local(t.Request.Model, failedAt)
	}
	if report != nil {
		return fmt.Errorf("%w; failure report not acknowledged", err)
	}
	return err
}

func (w *worker) runTask(ctx context.Context, t *protocol.Task, setStage func(taskStage)) error {
	dir, err := os.MkdirTemp(w.engine.temp, "vq-")
	if err != nil {
		return errors.New("temporary storage unavailable")
	}
	defer os.RemoveAll(dir)
	ref := ""
	if t.Request.Model == "Base" || t.Request.Model == "IndexTTS" {
		setStage(taskStage{name: "reference"})
		ref = filepath.Join(dir, "reference.wav")
		if err := w.reference(ctx, t, ref); err != nil {
			return err
		}
	}
	path := filepath.Join(dir, "audio.wav")
	total := 0
	if err := w.engine.synthesize(ctx, t, dir, ref, path, func(s taskStage) { total = s.total; setStage(s) }); err != nil {
		if os.Getenv("VQ_DEBUG") == "1" {
			log.Printf("local %s: %v", t.Request.Model, err)
		}
		return synthesisFailure{reason: synthesisReason(err)}
	}
	setStage(taskStage{name: "uploading", total: total})
	return w.upload(ctx, t, path)
}
