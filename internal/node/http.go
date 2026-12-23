package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ACnoway/voxquill/internal/wav"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/ACnoway/voxquill/internal/protocol"
)

var (
	errTransient = errors.New("temporary scheduler error")
	errLost      = errors.New("job cancelled or lease lost")
)

// request returns a response owned by the caller only on an accepted status.
func (w *worker) request(ctx context.Context, t *protocol.Task, method, action string, body io.Reader, size int64) (*http.Response, error) {
	endpoint := w.server + "/worker/"
	if t != nil {
		endpoint += "jobs/" + t.ID + "/"
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+action, body)
	if err != nil {
		return nil, errors.New("invalid scheduler endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+w.token)
	if t != nil {
		req.Header.Set("X-Lease", t.Lease)
	}
	switch method {
	case http.MethodPost:
		req.Header.Set("Content-Type", "application/json")
	case http.MethodPut:
		req.Header.Set("Content-Type", "audio/wav")
		req.ContentLength = size
	}
	res, err := w.client.Do(req)
	if err != nil {
		return nil, errTransient
	}
	code := res.StatusCode
	if (code == 204 && action != "reference") || (code == 200 && (action == "claim" || action == "reference")) {
		return res, nil
	}
	res.Body.Close()
	switch {
	case code == 409 && t != nil:
		return nil, errLost
	case code == 408 || code == 425 || code == 429 || code >= 500:
		return nil, errTransient
	default:
		return nil, fmt.Errorf("scheduler rejected %s (HTTP %d)", action, code)
	}
}

func (w *worker) next(parent context.Context) (*protocol.Task, error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	data, _ := json.Marshal(w.claim)
	res, err := w.request(ctx, nil, http.MethodPost, "claim", bytes.NewReader(data), 0)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == 204 {
		return nil, nil
	}
	const maxJSON = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxJSON+1))
	if err != nil {
		return nil, errTransient
	}
	var t protocol.Task
	if len(raw) > maxJSON || json.Unmarshal(raw, &t) != nil || !jobID.MatchString(t.ID) || t.ID == "." || t.ID == ".." || !validToken(t.Lease) {
		return nil, errors.New("invalid scheduler task")
	}
	return &t, nil
}

func (w *worker) post(parent context.Context, t *protocol.Task, action string, payload any) error {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	data, err := json.Marshal(payload)
	if err != nil {
		return errors.New("invalid status payload")
	}
	res, err := w.request(ctx, t, http.MethodPost, action, bytes.NewReader(data), 0)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

func (w *worker) reference(parent context.Context, t *protocol.Task, path string) error {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	res, err := w.request(ctx, t, http.MethodGet, "reference", nil, 0)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// 30 seconds at 96 kHz, stereo PCM16 plus container overhead. Rewrite
	// locally to discard metadata and never pass arbitrary chunks to Python.
	const limit = 12 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("reference download failed")
	}
	clip, err := wav.Parse(data)
	if err != nil || clip.Format != wav.PCM16 || clip.Frames() > 30*clip.Rate {
		return errors.New("invalid PCM16 reference")
	}
	if err := wav.Write(path, func(out *wav.Writer) error { return out.Append(clip, 0) }); err != nil {
		return errors.New("reference preparation failed")
	}
	return nil
}

func (w *worker) upload(ctx context.Context, t *protocol.Task, path string) error {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return errLost
		}
		err := w.putFile(ctx, t, path)
		if !errors.Is(err, errTransient) || attempt == 3 {
			return err
		}
		wait(ctx, time.Second<<attempt)
	}
}

func (w *worker) putFile(parent context.Context, t *protocol.Task, path string) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	f, err := os.Open(path)
	if err != nil {
		return errors.New("audio unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= wav.HeaderSize || info.Size() > wav.MaxAudio {
		return errors.New("invalid audio size")
	}
	res, err := w.request(ctx, t, http.MethodPut, "audio", f, info.Size())
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}
