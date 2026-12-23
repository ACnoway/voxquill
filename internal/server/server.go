package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func Open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	if dsn == "" {
		return nil, errors.New("DATABASE_URL required")
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL configuration")
	}
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, err := db.Begin(c)
	if err == nil {
		// Serialize initial schema creation across CLI and server processes.
		_, err = tx.Exec(c, "SELECT pg_advisory_xact_lock(83677218)")
		if err == nil {
			_, err = tx.Exec(c, schema)
		}
		if err == nil {
			err = tx.Commit(c)
		} else {
			_ = tx.Rollback(c)
		}
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize PostgreSQL: %w", err)
	}
	return db, nil
}

type App struct {
	db          *pgxpool.Pool
	dir, origin string
	workerHash  []byte
	secure      bool
	throttle    loginGate
}

func New(db *pgxpool.Pool, dir, origin, token string) (*App, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || origin != u.Scheme+"://"+u.Host || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return nil, errors.New("VQ_ORIGIN must be an HTTPS origin without trailing slash (HTTP allowed for loopback only)")
	}
	if len(token) < 32 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return nil, errors.New("VQ_WORKER_TOKEN: supply at least 32 random printable characters")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &App{db: db, dir: dir, origin: origin, workerHash: digest(token), secure: u.Scheme == "https"}, nil
}
func digest(s string) []byte { d := sha256.Sum256([]byte(s)); return d[:] }
func randomID() string       { var buf [24]byte; rand.Read(buf[:]); return hex.EncodeToString(buf[:]) }
func respond(w http.ResponseWriter, status int, v any) error {
	if v != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
	return nil
}
func ok(w http.ResponseWriter, v any) error { return respond(w, 200, v) }
func empty(w http.ResponseWriter) error     { return respond(w, 204, nil) }

type issue struct {
	status int
	msg    string
}

func (e issue) Error() string { return e.msg }
func bad(msg string) error    { return issue{400, msg} }

var unauthorized = issue{401, "请登录或检查访问凭据"}
var lost = issue{409, "任务已取消或租约失效"}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		return issue{415, "请使用 JSON"}
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return bad("无效的 JSON 请求或请求过大")
	}
	return nil
}

type endpoint func(http.ResponseWriter, *http.Request) error

func (a *App) wrap(fn endpoint, access string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		var err error
		switch access {
		case "worker":
			auth := r.Header.Get("Authorization")
			token, found := strings.CutPrefix(auth, "Bearer ")
			if !found || subtle.ConstantTimeCompare(digest(token), a.workerHash) != 1 {
				err = unauthorized
			}
		case "user":
			var owner string
			owner, err = a.authenticate(r)
			r.SetPathValue("owner", owner)
		}
		if err == nil {
			err = fn(w, r)
		}
		if err == nil {
			return
		}
		var failure issue
		switch {
		case errors.As(err, &failure):
		case errors.Is(err, pgx.ErrNoRows), errors.Is(err, os.ErrNotExist):
			failure = issue{404, "记录不存在"}
		case errors.Is(err, context.Canceled):
			return
		default:
			log.Printf("%s failed: %v", r.Pattern, err)
			failure = issue{500, "服务器暂时无法处理请求"}
		}
		_ = respond(w, failure.status, map[string]string{"error": failure.msg})
	}
}
func (a *App) Handler(files fs.FS) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/login", a.wrap(a.login, "public"))
	for route, fn := range map[string]endpoint{
		"GET /api/me": a.me, "POST /api/logout": a.logout, "GET /api/status": a.status,
		"POST /api/jobs": a.submit, "GET /api/jobs": a.jobs, "GET /api/jobs/{id}": a.job,
		"POST /api/jobs/{id}/cancel": a.cancel, "GET /api/jobs/{id}/audio": a.audio,
		"GET /api/voices": a.voices, "POST /api/voices": a.addVoice, "PATCH /api/voices/{id}": a.editVoice,
		"GET /api/voices/{id}/audio": a.voiceAudio, "POST /api/bundle": a.bundle,
	} {
		m.HandleFunc(route, a.wrap(fn, "user"))
	}
	for route, fn := range map[string]endpoint{
		"POST /worker/claim": a.claim, "POST /worker/jobs/{id}/heartbeat": a.heartbeat,
		"GET /worker/jobs/{id}/reference": a.reference, "PUT /worker/jobs/{id}/audio": a.finish,
		"POST /worker/jobs/{id}/fail": a.fail,
	} {
		m.HandleFunc(route, a.wrap(fn, "worker"))
	}
	if files != nil {
		m.Handle("GET /", http.FileServerFS(files))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; media-src 'self' blob:; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		if origin := r.Header.Get("Origin"); origin != "" && origin != a.origin || r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Method != "GET" {
			_ = respond(w, 403, map[string]string{"error": "来源不匹配，请检查 VQ_ORIGIN"})
			return
		}
		m.ServeHTTP(w, r)
	})
}
