package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/ACnoway/voxquill/internal/wav"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ACnoway/voxquill/internal/protocol"
)

func TestServerURL(t *testing.T) {
	for _, s := range []string{"http://127.0.0.1:9000", "http://[::1]", "http://localhost", "https://scheduler.example/tts/"} {
		if _, err := serverURL(s); err != nil {
			t.Errorf("rejected %s", s)
		}
	}
	for _, s := range []string{"", "http://192.168.1.2", "http://localhost.invalid", "https://u:p@example.org", "ftp://127.0.0.1", "https://example.org?x=y"} {
		if _, err := serverURL(s); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testWorker(t *testing.T) *worker {
	t.Helper()
	t.Setenv("VQ_SERVER", "https://scheduler.invalid/")
	t.Setenv("VQ_WORKER_TOKEN", "unit-test-token")
	t.Setenv("VQ_NODE", "")
	t.Setenv("VQ_ROOT", t.TempDir())
	t.Setenv("VQ_MOCK", "1")
	t.Setenv("VQ_ONCE", "1")
	w, err := envConfig().newWorker()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestStatusReflectsSchedulerResponse(t *testing.T) {
	for _, code := range []int{http.StatusNoContent, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
			}))
			defer ts.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var updates []Status
			cfg := Config{Server: ts.URL, Token: "test-only", Root: t.TempDir(), Mock: true}
			cfg.Status = func(s Status) {
				updates = append(updates, s)
				if len(updates) == 2 {
					cancel()
				}
			}
			if err := cfg.Run(ctx); err != nil {
				t.Fatal(err)
			}
			if len(updates) != 2 || updates[0].Online || updates[1].Online != (code == http.StatusNoContent) || updates[0].State == updates[1].State {
				t.Fatalf("unexpected worker status: %+v", updates)
			}
		})
	}
}

func TestTaskProgress(t *testing.T) {
	for i := 1; i <= 3; i++ {
		stage := taskStage{name: "synthesizing", current: i, total: 3}
		p := stage.local("Base")
		if p.Completed != i-1 || p.Total != 3 || p.Model != "Base" || (p.Message != "") != (i == 1) {
			t.Fatal(p)
		}
		if i == 2 && (stage.wire() != "synthesizing 2/3" || p.Phase != "正在合成 · 2/3") {
			t.Fatal(stage, p)
		}
	}
	if p := (taskStage{name: "uploading", total: 3}).local("Base"); p.Completed != 3 || p.Phase != "上传结果" {
		t.Fatal(p)
	}
}

func TestMockLeaseAndUploadRetry(t *testing.T) {
	w := testWorker(t)
	var phases []string
	w.status = func(s Status) {
		phases = append(phases, s.Phase)
		if s.Model != "Base" || !s.Online {
			t.Error(s)
		}
	}
	var first []byte
	var puts, refs int
	w.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer unit-test-token" {
			t.Error("missing bearer token")
		}
		if r.URL.Path != "/worker/claim" && r.Header.Get("X-Lease") != "lease-1" {
			t.Error("missing lease")
		}
		if r.Body != nil {
			defer r.Body.Close()
		}
		res := &http.Response{StatusCode: 204, Body: http.NoBody}
		switch r.Method + " " + r.URL.Path {
		case "POST /worker/claim":
			var c protocol.Claim
			if json.NewDecoder(r.Body).Decode(&c) != nil || c.Node != "home-pc" || len(c.Models) != 4 || r.Header.Get("X-Lease") != "" {
				t.Error("incorrect claim")
			}
			res.StatusCode = 200
			res.Body = io.NopCloser(strings.NewReader(`{"id":"job-1","lease":"lease-1","request":{"model":"Base","voice":"../../private","input":"Hello"}}`))
		case "GET /worker/jobs/job-1/reference":
			refs++
			res.StatusCode = 200
			res.Body = io.NopCloser(bytes.NewReader(append(wav.Header(16000, 4), 1, 0, 2, 0)))
		case "PUT /worker/jobs/job-1/audio":
			puts++
			b, err := io.ReadAll(r.Body)
			clip, parseErr := wav.Parse(b)
			if err != nil || parseErr != nil || clip.Channels != 1 || clip.Format != wav.PCM16 || int64(len(b)) != r.ContentLength || r.Header.Get("Content-Type") != "audio/wav" {
				t.Error("invalid upload")
			}
			if puts == 1 {
				first = b
				res.StatusCode = 503
			} else if !bytes.Equal(first, b) {
				t.Error("retry did not replay identical audio")
			}
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		return res, nil
	})
	ctx := context.Background()
	task, err := w.next(ctx)
	if err != nil || task == nil {
		t.Fatalf("claim: %v", err)
	}
	if err := w.process(ctx, task, time.Now()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(phases, ", ") != "准备任务, 下载参考音频, 上传结果" {
		t.Fatal(phases)
	}
	if refs != 1 || puts != 2 {
		t.Fatalf("references=%d uploads=%d", refs, puts)
	}
	if files, err := os.ReadDir(w.engine.temp); err != nil || len(files) != 0 {
		t.Error("job temporary files not removed")
	}
}

func TestSynthesisFailureIsLocalOnly(t *testing.T) {
	w := testWorker(t)
	w.engine.mock = false
	// An invalid speaker fails before Python starts. Exercise both the
	// actual scheduler failure body and the local error shown by the GUI.
	var posted string
	w.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/worker/jobs/job/fail" {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		data, _ := io.ReadAll(r.Body)
		posted = string(data)
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})
	task := &protocol.Task{ID: "job", Lease: "lease", Request: protocol.Request{Model: "CustomVoice", Input: "private text", Voice: "private speaker"}}
	err := w.process(context.Background(), task, time.Now())
	if err == nil || !strings.Contains(err.Error(), "CustomVoice · 检查参数") || strings.Contains(err.Error(), "private") {
		t.Fatalf("local diagnostic: %v", err)
	}
	if posted != `{"error":"speech synthesis failed"}` {
		t.Fatalf("unexpected wire error: %s", posted)
	}
}

func TestLostLeaseStopsJobWithoutFailurePost(t *testing.T) {
	w := testWorker(t)
	calls := 0
	w.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Body != nil {
			r.Body.Close()
		}
		return &http.Response{StatusCode: 409, Body: http.NoBody}, nil
	})
	task := &protocol.Task{ID: "job", Lease: "lease", Request: protocol.Request{Model: "IndexTTS", Input: "abc"}}
	if err := w.process(context.Background(), task, time.Now()); !errors.Is(err, errLost) || calls != 1 {
		t.Fatalf("expected cancellation after a single request, got %v (%d calls)", err, calls)
	}
}
