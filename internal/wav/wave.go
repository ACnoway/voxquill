package wav

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
)

const (
	PCM16      = 1
	ieeeFloat  = 3
	HeaderSize = 44
	MaxAudio   = 128 << 20 // includes RIFF header
)

var (
	le         = binary.LittleEndian
	ErrInvalid = errors.New("invalid or unsupported WAV")
)

type Clip struct {
	Rate, Channels, Format int
	Data                   []byte
}

func (c Clip) Frames() int {
	width := 2
	if c.Format == ieeeFloat {
		width = 4
	}
	return len(c.Data) / (c.Channels * width)
}

// Parse accepts ordinary and extensible little-endian WAV. In particular,
// libsndfile FLOAT files can include fact, PEAK and other non-audio chunks.
func Parse(raw []byte) (Clip, error) {
	var c Clip
	if len(raw) < 12 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WAVE" || uint64(le.Uint32(raw[4:]))+8 != uint64(len(raw)) {
		return c, ErrInvalid
	}
	var format []byte
	for p := raw[12:]; len(p) > 0; {
		if len(p) < 8 {
			return c, ErrInvalid
		}
		n := uint64(le.Uint32(p[4:]))
		padded := n + n%2
		if padded > uint64(len(p)-8) {
			return c, ErrInvalid
		}
		switch string(p[:4]) {
		case "fmt ":
			if format != nil || n < 16 {
				return c, ErrInvalid
			}
			format = p[8 : 8+n]
		case "data":
			if c.Data != nil || n == 0 {
				return c, ErrInvalid
			}
			c.Data = p[8 : 8+n]
		}
		p = p[8+padded:]
	}
	if format == nil || c.Data == nil {
		return c, ErrInvalid
	}
	c.Format = int(le.Uint16(format))
	c.Channels = int(le.Uint16(format[2:]))
	c.Rate = int(le.Uint32(format[4:]))
	bits := int(le.Uint16(format[14:]))
	if c.Format == 0xfffe {
		// KSDATAFORMAT_SUBTYPE_PCM / IEEE_FLOAT, GUID first word holds the tag.
		tail := []byte{0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}
		if len(format) < 40 || le.Uint16(format[16:]) < 22 || !bytes.Equal(format[26:40], tail) {
			return c, ErrInvalid
		}
		c.Format = int(le.Uint16(format[24:]))
	}
	if (c.Format != PCM16 || bits != 16) && (c.Format != ieeeFloat || bits != 32) {
		return c, ErrInvalid
	}
	align := bits / 8 * c.Channels
	if c.Channels < 1 || c.Channels > 2 || c.Rate < 8000 || c.Rate > 96000 ||
		int(le.Uint16(format[12:])) != align || len(c.Data)%align != 0 || int(le.Uint32(format[8:])) != c.Rate*align {
		return c, ErrInvalid
	}
	return c, nil
}

func Header(rate, size int) []byte {
	b := make([]byte, HeaderSize)
	copy(b, "RIFF")
	le.PutUint32(b[4:], uint32(size+36))
	copy(b[8:], "WAVEfmt ")
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], PCM16)
	le.PutUint16(b[22:], 1)
	le.PutUint32(b[24:], uint32(rate))
	le.PutUint32(b[28:], uint32(rate*2))
	le.PutUint16(b[32:], 2)
	le.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	le.PutUint32(b[40:], uint32(size))
	return b
}

// Assemble on disk, so a long task doesn't retain all of its rendered parts.
type Writer struct {
	file       *os.File
	Rate, size int
}

func Write(path string, fill func(*Writer) error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	w := &Writer{file: f}
	if _, err = f.Write(make([]byte, HeaderSize)); err == nil {
		err = fill(w)
	}
	if err == nil && w.size == 0 {
		err = ErrInvalid
	}
	if err == nil {
		_, err = f.WriteAt(Header(w.Rate, w.size), 0)
	}
	return errors.Join(err, f.Close())
}

func (w *Writer) Append(c Clip, pauseMS int) error {
	if (w.Rate != 0 && w.Rate != c.Rate) || pauseMS < 0 || pauseMS > 2000 {
		return ErrInvalid
	}
	w.Rate = c.Rate
	gap := 0
	if w.size > 0 {
		gap = c.Rate * pauseMS / 1000
	}
	frames := c.Frames()
	if frames+gap > (MaxAudio-HeaderSize-w.size)/2 {
		return errors.New("audio exceeds upload limit")
	}
	if gap > 0 {
		if _, err := w.file.Write(make([]byte, gap*2)); err != nil {
			return err
		}
	}
	p := c.Data
	nonzero := false
	buf := make([]byte, 32<<10)
	for left := frames; left > 0; {
		n := min(left, len(buf)/2)
		for i := 0; i < n; i++ {
			var v float64
			for ch := 0; ch < c.Channels; ch++ {
				if c.Format == PCM16 {
					v += float64(int16(le.Uint16(p)))
					p = p[2:]
				} else {
					v += float64(math.Float32frombits(le.Uint32(p))) * 32768
					p = p[4:]
				}
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return ErrInvalid
			}
			sample := int16(math.Round(max(-32768.0, min(32767.0, v/float64(c.Channels)))))
			nonzero = nonzero || sample != 0
			le.PutUint16(buf[2*i:], uint16(sample))
		}
		if _, err := w.file.Write(buf[:2*n]); err != nil {
			return err
		}
		left -= n
	}
	if !nonzero {
		return ErrInvalid
	}
	w.size += 2 * (gap + frames)
	return nil
}
