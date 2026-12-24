package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ACnoway/voxquill/internal/protocol"
	"github.com/ACnoway/voxquill/internal/wav"
)

func TestWorkflow(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { workflow(t, "") })
	if dsn := os.Getenv("VQ_TEST_DB"); dsn != "" {
		t.Run("PostgreSQL", func(t *testing.T) { workflow(t, dsn) })
	}
}
func workflow(t *testing.T, dsn string) {
	dir := t.TempDir()
	ctx := context.Background()
	db, err := Open(ctx, dsn, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	var exists bool
	if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts)`).Scan(&exists); err != nil || exists {
		t.Fatal("requires empty test database")
	}
	const password = "test-login-not-for-deployment"
	checkManagement(t, db, dir, password)
	user, err := RotateKey(ctx, db, "author")
	if err != nil {
		t.Fatal(err)
	}
	other, err := RotateKey(ctx, db, "other")
	if err != nil {
		t.Fatal(err)
	}
	token := randomID()

	app, err := New(db, dir, "https://test.invalid", token)
	if err != nil {
		t.Fatal(err)
	}
	h := app.Handler(nil)
	call := func(method, path, key, lease string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		var data []byte
		typ := "application/json"
		switch b := body.(type) {
		case []byte:
			data = b
			typ = "audio/wav"
		case string:
			data = []byte(b)
		default:
			data, _ = json.Marshal(b)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(data))
		r.Header.Set("Content-Type", typ)
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("X-Lease", lease)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %.200s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	login := call("POST", "/api/login", "", "", map[string]string{"username": "author", "password": password}, 200)
	cookie := login.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie flags")
	}
	for _, p := range []struct {
		method, path, origin string
		code                 int
	}{{"GET", "/api/me", "", 200}, {"POST", "/api/logout", "https://wrong.example", 403}, {"POST", "/api/logout", "https://test.invalid", 204}, {"GET", "/api/me", "", 401}} {
		r := httptest.NewRequest(p.method, p.path, nil)
		r.AddCookie(cookie)
		r.Header.Set("Origin", p.origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != p.code {
			t.Fatalf("cookie %s got %d", p.path, w.Code)
		}
	}
	call("GET", "/api/jobs", token, "", nil, 401)
	call("POST", "/worker/claim", user, "", nil, 401)
	const submit = `[{"model":"CustomVoice","voice":"Vivian","input":"测试配音"}]`
	call("POST", "/api/jobs", user, "", `[{"model":"CustomVoice","voice":"Vivian","input":"a"},{"model":"Base","voice":"missing","input":"b"}]`, 400)
	if strings.TrimSpace(call("GET", "/api/jobs", user, "", nil, 200).Body.String()) != "[]" {
		t.Fatal("partial batch committed")
	}
	call("POST", "/api/jobs", user, "", submit, 202)
	// Simulate server restart with no node online; the queue must survive.
	db.Close()
	db, err = Open(ctx, dsn, dir)
	if err != nil {
		t.Fatal(err)
	}
	app, err = New(db, dir, "https://test.invalid", token)
	if err != nil {
		t.Fatal(err)
	}
	h = app.Handler(nil)
	const claim = `{"node":"test","models":["CustomVoice","Base"]}`
	var wg sync.WaitGroup
	claimed := make(chan protocol.Task, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "/worker/claim", strings.NewReader(claim))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code == 204 {
				return
			}
			var job protocol.Task
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &job) != nil {
				t.Errorf("bad claim: %d %s", w.Code, w.Body)
				return
			}
			claimed <- job
		}()
	}
	wg.Wait()
	close(claimed)
	if len(claimed) != 1 {
		t.Fatalf("expected exactly one claim, got %d", len(claimed))
	}
	task := <-claimed
	path := "/worker/jobs/" + task.ID
	url := "/api/jobs/" + task.ID
	call("GET", url, other, "", nil, 404)
	call("POST", url+"/cancel", other, "", nil, 409)
	call("POST", path+"/heartbeat", token, "wrong", `{}`, 409)
	call("POST", path+"/heartbeat", token, task.Lease, `{"stage":"rendering"}`, 204)
	if _, err := db.ExecContext(ctx, `UPDATE jobs SET deadline=`+db.clock(-1)+` WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := app.reap(ctx); err != nil {
		t.Fatal(err)
	}
	getTask := func() protocol.Task {
		var next protocol.Task
		w := call("POST", "/worker/claim", token, "", claim, 200)
		if err := json.Unmarshal(w.Body.Bytes(), &next); err != nil {
			t.Fatal(err)
		}
		return next
	}
	next := getTask()
	if next.ID != task.ID || next.Lease == task.Lease {
		t.Fatal("expired lease not rotated")
	}
	audio := append(wav.Header(16000, 32000), bytes.Repeat([]byte{128, 0}, 16000)...)
	call("PUT", path+"/audio", token, task.Lease, audio, 409)
	call("PUT", path+"/audio", token, next.Lease, audio[:100], 400)
	call("PUT", path+"/audio", token, next.Lease, audio, 204)
	call("PUT", path+"/audio", token, next.Lease, audio, 204)
	if !bytes.Equal(call("GET", url+"/audio", user, "", nil, 200).Body.Bytes(), audio) {
		t.Fatal("audio mismatch")
	}
	call("GET", url+"/audio", other, "", nil, 404)
	ids := map[string][]string{"ids": {task.ID}}
	call("POST", "/api/bundle", other, "", ids, 404)
	z := call("POST", "/api/bundle", user, "", ids, 200).Body.Bytes()
	archive, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil || len(archive.File) != 1 {
		t.Fatal("bad zip")
	}
	addVoice := func(key, source string, want int) Voice {
		t.Helper()
		var form bytes.Buffer
		m := multipart.NewWriter(&form)
		m.WriteField("name", "测试音色")
		m.WriteField("transcript", "原文")
		if source != "" {
			m.WriteField("source", source)
		} else {
			file, _ := m.CreateFormFile("file", "test.wav")
			file.Write(audio)
		}
		m.Close()
		r := httptest.NewRequest("POST", "/api/voices", &form)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var v Voice
		if w.Code != want || want == 201 && json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("create voice: %d %s", w.Code, w.Body)
		}
		return v
	}
	addVoice(other, task.ID, 404)
	captured := addVoice(user, task.ID, 201)
	if captured.Transcript != "原文" || !bytes.Equal(call("GET", "/api/voices/"+captured.ID+"/audio", user, "", nil, 200).Body.Bytes(), audio) {
		t.Fatal("voice from completed job lost transcript or audio")
	}
	call("GET", "/api/voices/"+captured.ID+"/audio", other, "", nil, 404)
	v := addVoice(user, "", 201)
	call("GET", "/api/voices/"+v.ID+"/audio", other, "", nil, 404)
	clone := fmt.Sprintf(`[{"model":"Base","input":"hello","voice":%q}]`, v.ID)
	call("POST", "/api/jobs", other, "", clone, 400)
	call("POST", "/api/jobs", user, "", clone, 202)
	ref := getTask()
	addVoice(user, ref.ID, 404)
	if ref.Transcript != "原文" {
		t.Fatal("lost transcript")
	}
	p := "/worker/jobs/" + ref.ID
	call("GET", p+"/reference", token, next.Lease, nil, 409)
	call("GET", p+"/reference", token, ref.Lease, nil, 200)
	call("POST", "/api/jobs/"+ref.ID+"/cancel", user, "", nil, 204)
	call("PUT", p+"/audio", token, ref.Lease, audio, 409)
	call("POST", "/api/jobs", user, "", submit, 202)
	failed := getTask()
	call("POST", "/worker/jobs/"+failed.ID+"/fail", token, failed.Lease, `{"error":"failed"}`, 204)
	if bin := os.Getenv("VQ_TEST_WORKER"); bin != "" {
		ts := httptest.NewServer(h)
		defer ts.Close()
		job := call("POST", "/api/jobs", user, "", clone, 202)
		var batch []Job
		if err := json.Unmarshal(job.Body.Bytes(), &batch); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = []string{"VQ_ONCE=1", "VQ_MOCK=1", "VQ_WORKER_TOKEN=" + token, "VQ_SERVER=" + ts.URL, "VQ_ROOT=" + t.TempDir()}
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("mock worker %v: %s", e, b)
		}
		resp, e := http.NewRequest("GET", ts.URL+"/api/jobs/"+batch[0].ID+"/audio", nil)
		if e != nil {
			t.Fatal(e)
		}
		resp.Header.Set("Authorization", "Bearer "+user)
		out, e := http.DefaultClient.Do(resp)
		if e != nil {
			t.Fatal(e)
		}
		defer out.Body.Close()
		data, _ := io.ReadAll(out.Body)
		if _, e = wav.Parse(data); e != nil {
			t.Fatal(e)
		}
	}
}
