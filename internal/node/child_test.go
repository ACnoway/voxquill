package node

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

type pipeBuffer struct{ bytes.Buffer }

func (*pipeBuffer) Close() error { return nil }

func TestPrivateModelProtocol(t *testing.T) {
	var in pipeBuffer
	out := strings.NewReader("native library output\n" +
		`TTS_RESULT {"ready":true}` + "\r\n" +
		`TTS_RESULT {"ok":true}` + "\n" +
		`TTS_RESULT {"error":"private diagnostics"}` + "\n")
	c := child{stdin: &in, scanner: bufio.NewScanner(out)}
	if err := c.call(nil); err != nil || in.Len() != 0 {
		t.Fatalf("unexpected handshake: %v", err)
	}
	text := "你好\nTTS_RESULT {\"ok\":true}"
	if err := c.call(map[string]string{"text": text}); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]string
	if bytes.Count(in.Bytes(), []byte{'\n'}) != 1 || json.Unmarshal(in.Bytes(), &decoded) != nil || decoded["text"] != text {
		t.Fatal("input did not round trip as exactly one protocol line")
	}
	if err := c.call(struct{}{}); !errors.Is(err, badReply) || strings.Contains(err.Error(), "private") {
		t.Fatal("model error not sanitized")
	}
}

func TestModelDiagnostics(t *testing.T) {
	for _, tc := range []struct{ kind, message, stage, phase, reason string }{
		{"OutOfMemoryError", "CUDA out of memory. Tried to allocate", "synthesizing 2/5", "合成 2/5", "显存不足"},
		{"OSError", "[WinError 1455]", "loading", "加载模型", "分页文件"},
		{"ModuleNotFoundError", "No module named torch", "loading", "加载模型", "依赖"},
		{"ValueError", "bad reference", "preparing voice", "处理参考音频", "ValueError"},
		{"RuntimeError", "CUDA unavailable", "loading", "加载模型", "CUDA 不可用"},
		{"privateKind", "unexpected error", "loading", "加载模型", "响应无效"},
	} {
		data, _ := json.Marshal(map[string]string{"kind": tc.kind, "error": tc.message + ` C:\private\secret.wav`})
		c := child{scanner: bufio.NewScanner(strings.NewReader("TTS_RESULT " + string(data)))}
		err := c.call(nil)
		if !errors.Is(err, badReply) || strings.Contains(err.Error(), "private") {
			t.Fatalf("unsafe adapter error: %v", err)
		}
		failure := synthesisFailure{reason: synthesisReason(errors.Join(err, nil))}
		local := failure.local("Base", tc.stage).Error()
		if !strings.Contains(local, tc.phase) || !strings.Contains(local, tc.reason) || strings.Contains(local, "private") || failure.Error() != "speech synthesis failed" {
			t.Errorf("local=%s, wire=%s", local, failure.Error())
		}
	}
}

func TestModelHandshakeRejectsWrongState(t *testing.T) {
	for _, line := range []string{"", "TTS_RESULT invalid", `TTS_RESULT {"ok":true}`, `TTS_RESULT {"error":"","ready":true}`} {
		c := child{scanner: bufio.NewScanner(io.NopCloser(strings.NewReader(line)))}
		if c.call(nil) == nil {
			t.Errorf("accepted invalid handshake %q", line)
		}
	}
}
