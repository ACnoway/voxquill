package node

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ACnoway/voxquill/engines"
)

// All executable, working directory and script choices come from local
// configuration. The model argument is checked against the advertised list.
type launch struct {
	python, script, cwd, venv string
}

func paths(root, model string) launch {
	env, script, cwd := "qwen3", engines.Qwen, root
	if model == "IndexTTS" {
		env, script, cwd = "index-tts", engines.Index, filepath.Join(root, "apps", "index-tts")
	}
	venv := filepath.Join(root, "envs", env)
	python := filepath.Join(venv, "bin", "python")
	if runtime.GOOS == "windows" {
		python = filepath.Join(venv, "Scripts", "python.exe")
	}
	return launch{python, script, cwd, venv}
}

// Use the same checkpoint directory for discovery and for the Python adapter.
func modelDir(models, name string) string {
	if name == "IndexTTS" {
		return filepath.Join(models, "index-tts", "2.5")
	}
	return filepath.Join(models, "qwen3", name)
}

// CheckModels returns the first missing path per model, or an empty string
// for models that can be advertised. It never runs Python or loads weights.
func CheckModels(root, models string) map[string]string {
	result := make(map[string]string)
	for _, name := range modelNames {
		result[name] = missingPath(root, models, name)
	}
	return result
}

func missingPath(root, models, name string) string {
	p := paths(root, name)
	if dir, err := os.Stat(p.cwd); err != nil || !dir.IsDir() {
		return p.cwd
	}
	files := []string{"config.json", "model.safetensors"}
	if name == "IndexTTS" {
		files = []string{
			"config.yaml", "codec.pth", "s2mel.pth", "gpt.pth", "qwen0.6bemo4-merge/model.safetensors",
			"hf_cache/bigvgan/bigvgan_generator.pt", "hf_cache/campplus_cn_common.bin", "hf_cache/w2v-bert-2.0/model.safetensors",
		}
	}
	if info, err := os.Stat(p.python); err != nil || !info.Mode().IsRegular() {
		return p.python
	}
	for _, file := range files {
		path := filepath.Join(modelDir(models, name), file)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func (p launch) environment(root, tmp string) []string {
	var env []string
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		key = strings.ToUpper(key)
		if !strings.HasPrefix(key, "VQ_") && key != "PYTHONPATH" && key != "PYTHONHOME" {
			env = append(env, pair)
		}
	}
	path := strings.Join([]string{filepath.Dir(p.python), filepath.Join(root, "runtime", "sox"), filepath.Join(root, "envs", "qwen3", "Scripts"), os.Getenv("PATH")}, string(os.PathListSeparator))
	// Limit native thread pools during GPU model initialization on Windows.
	if runtime.GOOS == "windows" {
		env = append(env, "OMP_NUM_THREADS=1", "MKL_NUM_THREADS=1")
	}
	return append(env,
		"PATH="+path, "VIRTUAL_ENV="+p.venv, "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8", "PYTHONNOUSERSITE=1",
		"HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "HF_HUB_DISABLE_TELEMETRY=1", "GRADIO_ANALYTICS_ENABLED=False",
		"TEMP="+tmp, "TMP="+tmp, "TMPDIR="+tmp,
		"HF_HOME="+filepath.Join(root, "cache", "hf"), "TORCH_HOME="+filepath.Join(root, "cache", "torch"),
		"NUMBA_CACHE_DIR="+filepath.Join(root, "cache", "numba"), "UV_CACHE_DIR="+filepath.Join(root, "cache", "uv"),
		"UV_PYTHON_INSTALL_DIR="+filepath.Join(root, "runtime", "python"))
}

type child struct {
	name    string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	scanner *bufio.Scanner
}

var errNativeLoad = errors.New("native model loader exited during initialization")

func (e *engine) startChild(ctx context.Context, name string) (*child, error) {
	c, err := e.launchChild(ctx, name)
	// A Windows native loader may exit while mapping weights just after a
	// model switch. Retry the handshake once, never an in-flight synthesis.
	if errors.Is(err, errNativeLoad) && ctx.Err() == nil {
		log.Print("model loader exited during startup; retrying once in 5 seconds")
		wait(ctx, 5*time.Second)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return e.launchChild(ctx, name)
	}
	return c, err
}

func (e *engine) launchChild(ctx context.Context, name string) (*child, error) {
	p := paths(e.root, name)
	// The process outlives individual job contexts. exchange handles cancellation
	// while the child is active; idle release sends EOF between jobs.
	cmd := exec.Command(p.python, "-u", "-c", p.script, name, e.root, modelDir(e.modelRoot, name))
	cmd.Dir = p.cwd
	cmd.Env = p.environment(e.root, e.temp)
	// Opt-in local diagnostics only: Python logs may include the submitted text.
	if os.Getenv("VQ_DEBUG") == "1" {
		cmd.Stderr = os.Stderr
		cmd.Env = append(cmd.Env, "PYTHONFAULTHANDLER=1")
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &child{name: name, cmd: cmd, stdin: in, stdout: out, scanner: bufio.NewScanner(out)}
	c.scanner.Buffer(make([]byte, 4096), 1<<20)
	if err := c.exchange(ctx, nil); err != nil {
		c.close()
		if runtime.GOOS == "windows" && cmd.ProcessState != nil && uint32(cmd.ProcessState.ExitCode()) == 0xc0000005 {
			return nil, errNativeLoad
		}
		return nil, err
	}
	return c, nil
}

var badReply = errors.New("model process failed")

// Exactly one exchange may be in flight. A nil request means the initial
// ready handshake. Both pipe writes and reads are subject to the deadline.
func (c *child) exchange(parent context.Context, req any) error {
	if err := parent.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.call(req) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		c.cmd.Process.Kill()
		c.stdin.Close()
		c.stdout.Close()
		<-done
		return ctx.Err()
	}
}

func (c *child) call(req any) error {
	if req != nil {
		if err := json.NewEncoder(c.stdin).Encode(req); err != nil {
			return badReply
		}
	}
	for c.scanner.Scan() {
		line, ok := strings.CutPrefix(c.scanner.Text(), "TTS_RESULT ")
		if !ok {
			continue
		}
		var reply struct {
			Ready bool            `json:"ready"`
			OK    bool            `json:"ok"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(line), &reply) != nil || reply.Error != nil || (req == nil && !reply.Ready) || (req != nil && !reply.OK) {
			return badReply
		}
		return nil
	}
	return badReply
}

func (c *child) close() {
	c.stdin.Close()
	timer := time.AfterFunc(5*time.Second, func() { c.cmd.Process.Kill() })
	if err := c.cmd.Wait(); err != nil && os.Getenv("VQ_DEBUG") == "1" {
		log.Printf("model process exited: %v", err)
	}
	timer.Stop()
}
