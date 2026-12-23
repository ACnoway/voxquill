package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ACnoway/voxquill/internal/protocol"
	"github.com/ACnoway/voxquill/internal/wav"
	"github.com/jackc/pgx/v5"
)

func (a *App) reap(ctx context.Context) error {
	_, err := a.db.Exec(ctx, `UPDATE jobs SET state=CASE WHEN attempts>=3 THEN 'failed' ELSE 'queued' END,
 error=CASE WHEN attempts>=3 THEN '节点多次离线，请重新提交' ELSE '' END,stage='',node=NULL,lease=NULL,deadline=NULL
 WHERE state='running' AND deadline<=now();
 DELETE FROM sessions WHERE expires<=now(); DELETE FROM nodes WHERE seen<now()-interval '1 day'`)
	return err
}
func (a *App) Maintain(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		if err := a.reap(ctx); err != nil && ctx.Err() == nil {
			log.Printf("queue maintenance: %v", err)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}
func (a *App) claim(w http.ResponseWriter, r *http.Request) error {
	var c protocol.Claim
	if err := decode(w, r, &c); err != nil {
		return err
	}
	if !namePattern.MatchString(c.Node) || len(c.Models) == 0 || len(c.Models) > len(models) {
		return bad("节点配置无效")
	}
	for _, model := range c.Models {
		if !slices.Contains(models, model) {
			return bad("未知模型")
		}
	}
	ctx := r.Context()
	if _, err := a.db.Exec(ctx, `INSERT INTO nodes(name) VALUES($1) ON CONFLICT(name) DO UPDATE SET seen=now()`, c.Node); err != nil {
		return err
	}
	t := protocol.Task{Lease: randomID()}
	// The claim and new lease are one atomic statement. A slow node never
	// holds a transaction open for the duration of a render.
	err := a.db.QueryRow(ctx, `WITH candidate AS (
 SELECT seq FROM jobs WHERE state='queued' AND request->>'model'=ANY($1::text[])
 ORDER BY seq FOR UPDATE SKIP LOCKED LIMIT 1)
 UPDATE jobs j SET state='running',attempts=attempts+1,node=$2,lease=$3,deadline=now()+interval '90 seconds',stage='准备中'
 FROM candidate c WHERE j.seq=c.seq RETURNING j.id,j.request,j.transcript`, c.Models, c.Node, t.Lease).Scan(&t.ID, &t.Request, &t.Transcript)
	if errors.Is(err, pgx.ErrNoRows) {
		return empty(w)
	}
	if err != nil {
		return err
	}
	return ok(w, t)
}

const leased = `id=$1 AND lease=$2 AND state='running' AND deadline>clock_timestamp()`

func (a *App) heartbeat(w http.ResponseWriter, r *http.Request) error {
	var p protocol.Progress
	if err := decode(w, r, &p); err != nil {
		return err
	}
	if len(p.Stage) > 256 {
		return bad("状态过长")
	}
	tag, err := a.db.Exec(r.Context(), `WITH beat AS (UPDATE jobs SET deadline=now()+interval '90 seconds',stage=$3 WHERE `+leased+` RETURNING node) UPDATE nodes SET seen=now() FROM beat WHERE name=beat.node`, r.PathValue("id"), r.Header.Get("X-Lease"), p.Stage)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return lost
	}
	return empty(w)
}
func (a *App) fail(w http.ResponseWriter, r *http.Request) error {
	var f protocol.Failure
	if err := decode(w, r, &f); err != nil {
		return err
	}
	if len(f.Error) > 512 || strings.TrimSpace(f.Error) == "" {
		f.Error = "生成失败"
	}
	tag, err := a.db.Exec(r.Context(), `UPDATE jobs SET state='failed',stage='',deadline=NULL,lease=NULL,error=$3 WHERE `+leased, r.PathValue("id"), r.Header.Get("X-Lease"), f.Error)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return lost
	}
	return empty(w)
}
func (a *App) reference(w http.ResponseWriter, r *http.Request) error {
	var id string
	err := a.db.QueryRow(r.Context(), `SELECT voice_id FROM jobs WHERE `+leased+` AND voice_id IS NOT NULL`, r.PathValue("id"), r.Header.Get("X-Lease")).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return lost
	}
	if err != nil {
		return err
	}
	return a.serve(w, r, id)
}

// Results use the worker's fixed mono PCM16 header. Stream the body to
// a fresh file, without buffering a potentially large render in memory.
func saveResult(src io.Reader, path string) (float64, error) {
	h := make([]byte, wav.HeaderSize)
	if _, err := io.ReadFull(src, h); err != nil {
		return 0, bad("无效音频")
	}
	rate := int(binary.LittleEndian.Uint32(h[24:]))
	size := int(binary.LittleEndian.Uint32(h[40:]))
	if rate < 8000 || rate > 96000 || size < 2 || size%2 != 0 || size > wav.MaxAudio-wav.HeaderSize || !bytes.Equal(h, wav.Header(rate, size)) {
		return 0, bad("无效的 PCM16 音频")
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	_, err = file.Write(h)
	if err == nil {
		var n int64
		n, err = io.Copy(file, io.LimitReader(src, int64(size)+1))
		if err == nil && n != int64(size) {
			err = bad("音频长度不匹配")
		}
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return 0, err
	}
	return float64(size) / 2 / float64(rate), nil
}
func (a *App) finish(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id, lease := r.PathValue("id"), r.Header.Get("X-Lease")
	var done bool
	err := a.db.QueryRow(ctx, `SELECT state='done' FROM jobs WHERE (`+leased+`) OR (id=$1 AND lease=$2 AND state='done')`, id, lease).Scan(&done)
	if errors.Is(err, pgx.ErrNoRows) {
		return lost
	}
	if err != nil {
		return err
	}
	if done {
		return empty(w)
	}
	artifact := randomID()
	path := a.path(artifact)
	seconds, err := saveResult(http.MaxBytesReader(w, r.Body, wav.MaxAudio), path)
	if err != nil {
		return err
	}
	// A cancellation or another claim during the upload must win. Never
	// overwrite an existing file, even on an overlapping retry.
	tag, err := a.db.Exec(ctx, `UPDATE jobs SET state='done',stage='',deadline=NULL,artifact=$3,seconds=$4 WHERE `+leased, id, lease, artifact, seconds)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		os.Remove(path)
		return lost
	}
	return empty(w)
}
