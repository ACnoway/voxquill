package server

import (
	"archive/zip"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/ACnoway/voxquill/internal/wav"
)

// Only server-generated random IDs read from the database are used as filenames.
func (a *App) path(id string) string { return filepath.Join(a.dir, id+".wav") }
func (a *App) serve(w http.ResponseWriter, r *http.Request, id string) error {
	w.Header().Set("Content-Type", "audio/wav")
	http.ServeFile(w, r, a.path(id))
	return nil
}
func (a *App) result(r *http.Request, id string) (string, error) {
	var file string
	err := a.db.QueryRowContext(r.Context(), `SELECT artifact FROM jobs WHERE id=$1 AND owner=$2 AND state='done'`, id, r.PathValue("owner")).Scan(&file)
	return file, err
}
func (a *App) audio(w http.ResponseWriter, r *http.Request) error {
	id, err := a.result(r, r.PathValue("id"))
	if err != nil {
		return err
	}
	return a.serve(w, r, id)
}
func (a *App) voiceAudio(w http.ResponseWriter, r *http.Request) error {
	var id string
	err := a.db.QueryRowContext(r.Context(), `SELECT id FROM voices WHERE id=$1 AND owner=$2`, r.PathValue("id"), r.PathValue("owner")).Scan(&id)
	if err != nil {
		return err
	}
	return a.serve(w, r, id)
}

type Voice struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Transcript string `json:"transcript"`
}

func (v *Voice) valid() bool {
	v.Name = strings.TrimSpace(v.Name)
	v.Transcript = strings.TrimSpace(v.Transcript)
	text := v.Name + v.Transcript
	return v.Name != "" && utf8.ValidString(text) && !strings.ContainsRune(text, 0) && utf8.RuneCountInString(v.Name) <= 60 && utf8.RuneCountInString(v.Transcript) <= 2000
}
func (a *App) voices(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), `SELECT id,name,transcript FROM voices WHERE owner=$1 ORDER BY created_at DESC`, r.PathValue("owner"))
	if err != nil {
		return err
	}
	defer rows.Close()
	list := make([]Voice, 0)
	for rows.Next() {
		var v Voice
		if err := rows.Scan(&v.ID, &v.Name, &v.Transcript); err != nil {
			return err
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, list)
}
func (a *App) editVoice(w http.ResponseWriter, r *http.Request) error {
	var v Voice
	if err := decode(w, r, &v); err != nil {
		return err
	}
	v.ID = r.PathValue("id")
	if !v.valid() {
		return bad("音色名称或参考文本无效")
	}
	tag, err := a.db.ExecContext(r.Context(), `UPDATE voices SET name=$1,transcript=$2 WHERE id=$3 AND owner=$4`, v.Name, v.Transcript, v.ID, r.PathValue("owner"))
	if err != nil {
		return err
	}
	n, err := tag.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return ok(w, v)
}
func (a *App) addVoice(w http.ResponseWriter, r *http.Request) error {
	const maxRef = 16 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxRef+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return bad("请上传不超过 16 MiB 的 WAV")
	}
	defer r.MultipartForm.RemoveAll()
	v := Voice{randomID(), r.PostFormValue("name"), r.PostFormValue("transcript")}
	if !v.valid() {
		return bad("音色名称或参考文本无效")
	}
	var src io.ReadCloser
	if key := r.PostFormValue("source"); key != "" {
		file, err := a.result(r, key)
		if err != nil {
			return err
		}
		src, err = os.Open(a.path(file))
		if err != nil {
			return err
		}
	} else {
		f, _, err := r.FormFile("file")
		if err != nil {
			return bad("请选择 WAV 音频")
		}
		src = f
	}
	defer src.Close()
	data, err := io.ReadAll(io.LimitReader(src, maxRef+1))
	if err != nil {
		return err
	}
	clip, err := wav.Parse(data)
	if err != nil || len(data) > maxRef || clip.Format != wav.PCM16 || clip.Frames() < clip.Rate || clip.Frames() > 30*clip.Rate {
		return bad("需要 1–30 秒、8–96 kHz 的 PCM16 WAV")
	}
	path := a.path(v.ID)
	// Strip metadata and downmix before exposing a reference to any worker.
	if err := wav.Write(path, func(out *wav.Writer) error { return out.Append(clip, 0) }); err != nil {
		os.Remove(path)
		if err == wav.ErrInvalid {
			return bad("参考声音静音或无效")
		}
		return err
	}
	_, err = a.db.ExecContext(r.Context(), `INSERT INTO voices(id,owner,name,transcript) VALUES($1,$2,$3,$4)`, v.ID, r.PathValue("owner"), v.Name, v.Transcript)
	if err != nil {
		return err
	}
	return respond(w, 201, v)
}
func (a *App) bundle(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if len(req.IDs) == 0 || len(req.IDs) > 100 {
		return bad("请选择 1–100 条音频")
	}
	files := make([]string, 0, len(req.IDs))
	var total int64
	for _, id := range req.IDs {
		file, err := a.result(r, id)
		if err != nil {
			return err
		}
		path := a.path(file)
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		total += st.Size()
		if total > 1<<30 {
			return bad("单次导出请控制在 1 GiB 内")
		}
		files = append(files, path)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="VoxQuill.zip"`)
	z := zip.NewWriter(w)
	defer z.Close()
	for i, path := range files {
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		dst, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%03d.wav", i+1), Method: zip.Store})
		if err == nil {
			_, err = io.Copy(dst, f)
		}
		f.Close()
		if err != nil {
			return nil
		}
	}
	return nil
}
