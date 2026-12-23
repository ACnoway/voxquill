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

func TestModelHandshakeRejectsWrongState(t *testing.T) {
	for _, line := range []string{"", "TTS_RESULT invalid", `TTS_RESULT {"ok":true}`, `TTS_RESULT {"error":"","ready":true}`} {
		c := child{scanner: bufio.NewScanner(io.NopCloser(strings.NewReader(line)))}
		if c.call(nil) == nil {
			t.Errorf("accepted invalid handshake %q", line)
		}
	}
}
