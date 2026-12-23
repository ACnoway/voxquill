package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ACnoway/voxquill/internal/protocol"
	"github.com/ACnoway/voxquill/internal/wav"
)

func (a *App) reap(ctx context.Context) error {
	return a.db.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE jobs SET state=CASE WHEN attempts>=3 THEN 'failed' ELSE 'queued' END,
 error=CASE WHEN attempts>=3 THEN '节点多次离线，请重新提交' ELSE '' END,stage='',node=NULL,lease=NULL,deadline=NULL
 WHERE state='running' AND deadline<=`+a.db.clock(0)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires<=`+a.db.clock(0)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE seen<`+a.db.clock(-86400))
		return err
	})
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
			return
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
	if node := r.PathValue("worker"); node != "" && node != c.Node {
		return issue{http.StatusForbidden, "节点身份不匹配"}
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
	if _, err := a.db.ExecContext(ctx, `INSERT INTO nodes(name) VALUES($1) ON CONFLICT(name) DO UPDATE SET seen=`+a.db.clock(0), c.Node); err != nil {
		return err
	}
	t := protocol.Task{Lease: randomID()}
	// Keep placeholders in first-use order for SQLite. Only the bound values
	// come from the worker; the SQL fragments are fixed by the server.
	modelExpr, lock := `json_extract(request,'$.model')`, ""
	if a.db.postgres {
		modelExpr, lock = `request->>'model'`, ` FOR UPDATE SKIP LOCKED`
	}
	params := make([]string, len(c.Models))
	args := []any{c.Node, t.Lease}
	for i, model := range c.Models {
		args = append(args, model)
		params[i] = "$" + strconv.Itoa(len(args))
	}
	// Select and lease in a single statement, never holding a lock during a render.
	var raw []byte
	err := a.db.QueryRowContext(ctx, `UPDATE jobs SET state='running',attempts=attempts+1,node=$1,lease=$2,deadline=`+a.db.clock(90)+`,stage='准备中'
 WHERE seq=(SELECT seq FROM jobs WHERE state='queued' AND `+modelExpr+` IN (`+strings.Join(params, ",")+`)
 ORDER BY seq LIMIT 1`+lock+`) AND state='queued' RETURNING id,request,transcript`, args...).Scan(&t.ID, &raw, &t.Transcript)
	if errors.Is(err, sql.ErrNoRows) {
		return empty(w)
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &t.Request); err != nil {
		return err
	}
	return ok(w, t)
}

func (a *App) liveLease() string {
	return `state='running' AND deadline>` + a.db.clock(0)
}

func (a *App) heartbeat(w http.ResponseWriter, r *http.Request) error {
	var p protocol.Progress
	if err := decode(w, r, &p); err != nil {
		return err
	}
	if len(p.Stage) > 256 {
		return bad("状态过长")
	}
	ctx := r.Context()
	err := a.db.write(ctx, func(tx *sql.Tx) error {
		var node string
		err := tx.QueryRowContext(ctx, `UPDATE jobs SET deadline=`+a.db.clock(90)+`,stage=$1 WHERE id=$2 AND lease=$3 AND `+a.liveLease()+` RETURNING node`, p.Stage, r.PathValue("id"), r.Header.Get("X-Lease")).Scan(&node)
		if errors.Is(err, sql.ErrNoRows) {
			return lost
		}
		if err != nil {
			return err
		}
		return checkJobUpdate(tx.ExecContext(ctx, `UPDATE nodes SET seen=`+a.db.clock(0)+` WHERE name=$1`, node))
	})
	if err != nil {
		return err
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
	err := checkJobUpdate(a.db.ExecContext(r.Context(), `UPDATE jobs SET state='failed',stage='',deadline=NULL,lease=NULL,error=$1 WHERE id=$2 AND lease=$3 AND `+a.liveLease(), f.Error, r.PathValue("id"), r.Header.Get("X-Lease")))
	if err != nil {
		return err
	}
	return empty(w)
}
func (a *App) reference(w http.ResponseWriter, r *http.Request) error {
	var id string
	err := a.db.QueryRowContext(r.Context(), `SELECT voice_id FROM jobs WHERE id=$1 AND lease=$2 AND `+a.liveLease()+` AND voice_id IS NOT NULL`, r.PathValue("id"), r.Header.Get("X-Lease")).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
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
	err := a.db.QueryRowContext(ctx, `SELECT state='done' FROM jobs WHERE id=$1 AND lease=$2 AND (state='done' OR (`+a.liveLease()+`))`, id, lease).Scan(&done)
	if errors.Is(err, sql.ErrNoRows) {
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
	tag, err := a.db.ExecContext(ctx, `UPDATE jobs SET state='done',stage='',deadline=NULL,artifact=$1,seconds=$2 WHERE id=$3 AND lease=$4 AND `+a.liveLease(), artifact, seconds, id, lease)
	if err != nil {
		return err
	}
	n, err := tag.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		os.Remove(path)
		return lost
	}
	return empty(w)
}
