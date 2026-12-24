package node

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/ACnoway/voxquill/internal/wav"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ACnoway/voxquill/internal/protocol"
)

var ErrNoModels = errors.New("no usable TTS models; run --check-models to inspect runtimes and weights")

type engine struct {
	root, temp string
	modelDirs  map[string]string
	models     []string
	mock       bool
	limit      int
	idle       time.Duration
	last       time.Time
	model      *child
}

func newEngine(root string, settings Config) (*engine, error) {
	e := &engine{root: root, modelDirs: make(map[string]string), temp: filepath.Join(root, "cache", "tmp"), mock: settings.Mock}
	if e.mock {
		for _, spec := range catalog {
			e.models = append(e.models, spec.name)
		}
	} else {
		models, err := settings.InspectModels()
		if err != nil {
			return nil, err
		}
		for _, m := range models {
			if m.Ready() {
				e.models = append(e.models, m.Name)
				e.modelDirs[m.Name] = m.Dir
			}
		}
	}
	if len(e.models) == 0 {
		return nil, ErrNoModels
	}
	if err := os.MkdirAll(e.temp, 0700); err != nil {
		return nil, errors.New("cannot create worker temporary directory")
	}
	cfg := struct {
		Chars int `json:"segment_chars"`
		Idle  int `json:"idle_seconds"`
	}{160, 300}
	if !e.mock {
		b, err := os.ReadFile(filepath.Join(root, "apps", "qwen3", "config.json"))
		if (err != nil && !os.IsNotExist(err)) || (err == nil && json.Unmarshal(b, &cfg) != nil) {
			return nil, errors.New("cannot read local TTS settings")
		}
	}
	e.limit = max(32, min(300, cfg.Chars))
	e.idle = time.Duration(cfg.Idle) * time.Second
	return e, nil
}

func (e *engine) release() {
	if e.model != nil {
		e.model.close()
		e.model = nil
	}
}

func (e *engine) expire() {
	if e.model != nil && e.idle > 0 && time.Since(e.last) >= e.idle {
		e.release()
	}
}

// Match the local engine's punctuation-first segmentation, measured in
// Unicode code points (not byte offsets). Don't split at very early commas.
func segments(input string, limit int) []string {
	var parts []string
	rest := []rune(strings.TrimSpace(input))
	for len(rest) > limit {
		cut, space := 0, 0
		for i, r := range rest[:limit] {
			if strings.ContainsRune("。！？，、；…!?;,.\n", r) {
				cut = i + 1
			}
			if i >= limit/3 && unicode.IsSpace(r) {
				space = i
			}
		}
		if cut < limit/3 {
			cut = space
		}
		if cut == 0 {
			cut = limit
		}
		parts = append(parts, strings.TrimSpace(string(rest[:cut])))
		rest = rest[cut:]
		for len(rest) > 0 && unicode.IsSpace(rest[0]) {
			rest = rest[1:]
		}
	}
	if len(rest) > 0 {
		parts = append(parts, string(rest))
	}
	return parts
}

var indexLanguages = map[string]string{
	"Chinese": "ZH", "English": "EN", "Japanese": "JA", "Spanish": "ES", "Arabic": "AR",
}

func (e *engine) synthesize(ctx context.Context, t *protocol.Task, dir, ref, path string, stage func(taskStage)) error {
	r := t.Request
	if !slices.Contains(e.models, r.Model) || strings.TrimSpace(r.Input) == "" || utf8.RuneCountInString(r.Input) > 20000 || r.PauseMS < 0 || r.PauseMS > 2000 {
		return errors.New("invalid synthesis request")
	}
	if e.mock {
		return smokeTone(path)
	}
	if r.Language == "" {
		r.Language = "Chinese"
	}
	if r.DurationFactor == 0 {
		r.DurationFactor = 1
	}
	if r.Model == "IndexTTS" {
		r.Language = indexLanguages[r.Language]
		if r.Language == "" || r.DurationFactor < .75 || r.DurationFactor > 1.30 {
			return errors.New("invalid IndexTTS options")
		}
		if len(r.Emotion) == 0 {
			r.Emotion = nil
		} else if len(r.Emotion) != 8 || strings.TrimSpace(r.Instructions) != "" {
			return errors.New("invalid IndexTTS emotion")
		}
		for _, v := range r.Emotion {
			if v < 0 || v > 1 {
				return errors.New("invalid IndexTTS emotion value")
			}
		}
	}
	if r.Model != "CustomVoice" {
		r.Voice = "" // never treat a reference ID as a speaker or file path
	} else if !slices.Contains([]string{"vivian", "serena", "uncle_fu", "dylan", "eric", "ryan", "aiden", "ono_anna", "sohee"}, strings.ToLower(r.Voice)) {
		return errors.New("unknown speaker")
	}
	if e.model == nil || e.model.name != r.Model {
		stage(taskStage{name: "loading"})
		e.release()
		if err := ctx.Err(); err != nil {
			return err
		}
		model, err := e.startChild(ctx, r.Model)
		if err != nil {
			return err
		}
		e.model = model
	}
	err := wav.Write(path, func(out *wav.Writer) error {
		if r.Model == "Base" {
			stage(taskStage{name: "preparing voice"})
			if err := e.model.exchange(ctx, map[string]string{"prepare": ref, "transcript": t.Transcript}); err != nil {
				return err
			}
		}
		parts := segments(r.Input, e.limit)
		for i, text := range parts {
			if err := ctx.Err(); err != nil {
				return err
			}
			stage(taskStage{name: "synthesizing", current: i + 1, total: len(parts)})
			part := filepath.Join(dir, "part.wav")
			msg := map[string]any{
				"text": text, "lang": r.Language, "out": part, "instructions": r.Instructions,
				"voice": r.Voice, "vector": r.Emotion, "duration": r.DurationFactor, "pause": r.PauseMS,
			}
			if r.Model == "IndexTTS" {
				msg["ref"] = ref
			}
			if err := e.model.exchange(ctx, msg); err != nil {
				return err
			}
			info, err := os.Lstat(part)
			if err != nil || !info.Mode().IsRegular() || info.Size() > wav.MaxAudio {
				return wav.ErrInvalid
			}
			b, err := os.ReadFile(part)
			if err != nil {
				return err
			}
			if err := os.Remove(part); err != nil {
				return err
			}
			clip, err := wav.Parse(b)
			if err != nil {
				return err
			}
			if err := out.Append(clip, r.PauseMS); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
	if err != nil {
		e.release()
	}
	e.last = time.Now()
	return err
}

// Explicit smoke-test mode only. A missing model or failed render never
// falls back to this path.
func smokeTone(path string) error {
	const rate = 24000
	data := make([]byte, 2*(rate/4))
	for i := 0; i < len(data)/2; i++ {
		v := int16(3000 * math.Sin(2*math.Pi*440*float64(i)/rate))
		binary.LittleEndian.PutUint16(data[2*i:], uint16(v))
	}
	return wav.Write(path, func(out *wav.Writer) error {
		return out.Append(wav.Clip{Rate: rate, Channels: 1, Format: wav.PCM16, Data: data}, 0)
	})
}
