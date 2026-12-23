package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ACnoway/voxquill/internal/protocol"
)

type Job struct {
	ID        string           `json:"id"`
	State     string           `json:"state"`
	Request   protocol.Request `json:"request"`
	Stage     string           `json:"stage"`
	Error     string           `json:"error"`
	CreatedAt time.Time        `json:"created_at"`
	Seconds   float64          `json:"seconds"`
}

var models = []string{"CustomVoice", "VoiceDesign", "Base", "IndexTTS"}
var speakers = []string{"Vivian", "Serena", "Uncle_Fu", "Dylan", "Eric", "Ryan", "Aiden", "Ono_Anna", "Sohee"}
var languages = []string{"Auto", "Chinese", "English", "Japanese", "Korean", "French", "German", "Spanish", "Italian", "Portuguese", "Russian"}
var indexLanguages = []string{"Chinese", "English", "Japanese", "Spanish", "Arabic"}

func check(q *protocol.Request) error {
	q.Input = strings.TrimSpace(q.Input)
	q.Instructions = strings.TrimSpace(q.Instructions)
	if q.Language == "" {
		q.Language = "Chinese"
	}
	if q.DurationFactor == 0 {
		q.DurationFactor = 1
	}
	if q.Input == "" || strings.ContainsRune(q.Input+q.Instructions, '\x00') || utf8.RuneCountInString(q.Instructions) > 2000 || q.PauseMS < 0 || q.PauseMS > 2000 || !slices.Contains(models, q.Model) {
		return bad("请检查文本、模型、停顿及声音描述")
	}
	if q.Model == "IndexTTS" {
		if !slices.Contains(indexLanguages, q.Language) || q.DurationFactor < 0.75 || q.DurationFactor > 1.3 {
			return bad("请检查 IndexTTS 语言或时长倍率")
		}
		if len(q.Emotion) != 0 && (len(q.Emotion) != 8 || q.Instructions != "") {
			return bad("请选择八项情绪值或文字描述之一")
		}
		for _, n := range q.Emotion {
			if n < 0 || n > 1 {
				return bad("情绪值必须在 0 到 1 之间")
			}
		}
	} else if !slices.Contains(languages, q.Language) || q.DurationFactor != 1 || len(q.Emotion) != 0 {
		return bad("请检查 Qwen3 语言及声音参数")
	}
	switch q.Model {
	case "CustomVoice":
		if !slices.Contains(speakers, q.Voice) {
			return bad("请选择预设音色")
		}
	case "VoiceDesign":
		q.Voice = ""
		if q.Instructions == "" {
			return bad("请填写声音描述")
		}
	case "Base", "IndexTTS":
		if !namePattern.MatchString(q.Voice) {
			return bad("请选择参考音色")
		}
	}
	return nil
}
func (a *App) submit(w http.ResponseWriter, r *http.Request) error {
	var in []protocol.Request
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if len(in) == 0 || len(in) > 100 {
		return bad("每批限 1–100 条任务")
	}
	total := 0
	for i := range in {
		if err := check(&in[i]); err != nil {
			return err
		}
		total += utf8.RuneCountInString(in[i].Input)
	}
	if total > 20000 {
		return bad("每批最多两万字")
	}
	owner := r.PathValue("owner")
	ctx := r.Context()
	out := make([]Job, 0, len(in))
	err := a.db.write(ctx, func(tx *sql.Tx) error {
		// Serialize submissions before counting. SQLite already holds an immediate write lock.
		if a.db.postgres {
			if _, err := tx.ExecContext(ctx, `SELECT 1 FROM accounts WHERE username=$1 FOR UPDATE`, owner); err != nil {
				return err
			}
		}
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM jobs WHERE owner=$1 AND state IN ('running','queued')`, owner).Scan(&active); err != nil {
			return err
		}
		if active+len(in) > 200 {
			return issue{429, "待处理任务不可超过 200 条"}
		}
		for _, q := range in {
			var ref, transcript string
			if q.Model == "Base" || q.Model == "IndexTTS" {
				ref = q.Voice
				err := tx.QueryRowContext(ctx, `SELECT transcript FROM voices WHERE owner=$1 AND id=$2`, owner, ref).Scan(&transcript)
				if errors.Is(err, sql.ErrNoRows) {
					return bad("参考音色不存在")
				}
				if err != nil {
					return err
				}
			}
			raw, err := json.Marshal(q)
			if err != nil {
				return err
			}
			job := Job{ID: randomID(), State: "queued", Request: q}
			err = tx.QueryRowContext(ctx, `INSERT INTO jobs(id,owner,request,voice_id,transcript) VALUES($1,$2,$3,nullif($4,''),$5) RETURNING created_at`, job.ID, owner, string(raw), ref, transcript).Scan(&job.CreatedAt)
			if err != nil {
				return err
			}
			out = append(out, job)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return respond(w, 202, out)
}

const columns = `id,state,request,stage,error,created_at,seconds`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var raw []byte
	if err := row.Scan(&j.ID, &j.State, &raw, &j.Stage, &j.Error, &j.CreatedAt, &j.Seconds); err != nil {
		return Job{}, err
	}
	if err := json.Unmarshal(raw, &j.Request); err != nil {
		return Job{}, err
	}
	return j, nil
}

func (a *App) jobs(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+columns+` FROM jobs WHERE owner=$1 AND (state IN ('queued','running') OR seq IN (SELECT seq FROM jobs WHERE owner=$1 ORDER BY seq DESC LIMIT 250)) ORDER BY seq DESC`, r.PathValue("owner"))
	if err != nil {
		return err
	}
	defer rows.Close()
	list := make([]Job, 0)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return err
		}
		list = append(list, j)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, list)
}
func (a *App) job(w http.ResponseWriter, r *http.Request) error {
	j, err := scanJob(a.db.QueryRowContext(r.Context(), `SELECT `+columns+` FROM jobs WHERE owner=$1 AND id=$2`, r.PathValue("owner"), r.PathValue("id")))
	if err != nil {
		return err
	}
	return ok(w, j)
}

func checkJobUpdate(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return lost
	}
	return nil
}

func (a *App) cancel(w http.ResponseWriter, r *http.Request) error {
	err := checkJobUpdate(a.db.ExecContext(r.Context(), `UPDATE jobs SET state='cancelled',stage='',lease=NULL,deadline=NULL WHERE owner=$1 AND id=$2 AND state IN ('queued','running')`, r.PathValue("owner"), r.PathValue("id")))
	if err != nil {
		return err
	}
	return empty(w)
}
func (a *App) status(w http.ResponseWriter, r *http.Request) error {
	var n int
	err := a.db.QueryRowContext(r.Context(), `SELECT count(*) FROM nodes WHERE seen>`+a.db.clock(-40)).Scan(&n)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"online": n > 0, "nodes": n})
}
