package wav

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func chunk(id string, body []byte) []byte {
	b := make([]byte, 8+len(body)+len(body)%2)
	copy(b, id)
	le.PutUint32(b[4:], uint32(len(body)))
	copy(b[8:], body)
	return b
}

func floatWave(samples ...float32) []byte {
	data := make([]byte, len(samples)*4)
	for i, v := range samples {
		le.PutUint32(data[4*i:], math.Float32bits(v))
	}
	fmtBody := Header(24000, 0)[20:36]
	le.PutUint16(fmtBody, 3)
	le.PutUint32(fmtBody[8:], 24000*4)
	le.PutUint16(fmtBody[12:], 4)
	le.PutUint16(fmtBody[14:], 32)
	b := []byte("RIFF....WAVE")
	b = append(b, chunk("JUNK", []byte{1, 2, 3})...)
	b = append(b, chunk("fmt ", fmtBody)...)
	b = append(b, chunk("fact", make([]byte, 4))...)
	b = append(b, chunk("PEAK", make([]byte, 16))...)
	b = append(b, chunk("data", data)...)
	b = append(b, chunk("LIST", []byte("INFO"))...)
	le.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func TestWaveFloatAndPCMWithPause(t *testing.T) {
	first, err := Parse(floatWave(-1.5, -.5, 0, .5, 1.5))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Parse(append(Header(24000, 4), 1, 0, 255, 255))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "joined.wav")
	err = Write(path, func(w *Writer) error {
		if err := w.Append(first, 1); err != nil {
			return err
		}
		return w.Append(second, 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(b)
	if err != nil || c.Rate != 24000 || c.Channels != 1 || c.Format != PCM16 || c.Frames() != 5+24+2 {
		t.Fatalf("bad output format: %v, %v", c, err)
	}
	want := []byte{0, 128, 0, 192, 0, 0, 0, 64, 255, 127}
	want = append(want, make([]byte, 48)...)
	want = append(want, second.Data...)
	if !bytes.Equal(c.Data, want) {
		t.Fatalf("got PCM %x, want %x", c.Data, want)
	}
}

func TestStereoDownmix(t *testing.T) {
	b := Header(16000, 8)
	le.PutUint16(b[22:], 2)
	le.PutUint32(b[28:], 64000)
	le.PutUint16(b[32:], 4)
	c, err := Parse(append(b, 10, 0, 20, 0, 0, 192, 0, 64))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mono.wav")
	if err := Write(path, func(w *Writer) error { return w.Append(c, 0) }); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(out, append(Header(16000, 4), 15, 0, 0, 0)) {
		t.Fatalf("bad downmix: %x, %v", out, err)
	}
}

func TestWaveRejectsMalformedAndUnusableAudio(t *testing.T) {
	badChunk := floatWave(1)
	le.PutUint32(badChunk[16:], 0xffffffff)
	for _, b := range [][]byte{nil, floatWave(1)[:45], badChunk, Header(8000, 0), append(Header(16000, 3), 1, 2, 3, 0)} {
		if _, err := Parse(b); err == nil {
			t.Errorf("unexpectedly accepted %x", b)
		}
	}
	for _, sample := range []float32{0, float32(math.NaN()), float32(math.Inf(1))} {
		c, err := Parse(floatWave(sample))
		if err != nil {
			t.Fatal(err)
		}
		err = Write(filepath.Join(t.TempDir(), "bad.wav"), func(w *Writer) error { return w.Append(c, 0) })
		if err == nil {
			t.Errorf("accepted sample %v", sample)
		}
	}
	c := Clip{16000, 1, PCM16, []byte{1, 0}}
	for _, w := range []Writer{{Rate: 24000}, {size: MaxAudio - HeaderSize}} {
		if err := w.Append(c, 0); err == nil {
			t.Error("did not enforce sample rate or output size")
		}
	}
}
