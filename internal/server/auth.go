package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type account struct {
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
	HasKey   bool   `json:"has_api_key"`
}

func validName(s string) bool { return namePattern.MatchString(s) && s != "." && s != ".." }
func passwordHash(user string, password []byte) ([]byte, error) {
	if !validName(user) || len(password) < 12 || len(password) > 72 {
		return nil, bad("用户名须为 1–64 个字母、数字或 ._-，密码须为 12–72 字节")
	}
	return bcrypt.GenerateFromPassword(password, 12)
}

// CLI only. A new first user becomes admin, but password resets never change roles.
func SetPassword(ctx context.Context, db *DB, user string, password []byte) error {
	hash, err := passwordHash(user, password)
	if err != nil {
		return err
	}
	return db.write(ctx, func(tx *sql.Tx) error {
		if err := db.lockSetup(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO accounts(username,password_hash,admin) VALUES($1,$2,NOT EXISTS(SELECT 1 FROM accounts)) ON CONFLICT(username) DO UPDATE SET password_hash=excluded.password_hash,api_key_hash=NULL`, user, hash)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE owner=$1`, user)
		return err
	})
}

// Upgrade pre-role PostgreSQL accounts by explicit operator choice only.
func Promote(ctx context.Context, db *DB, user string) error {
	return db.write(ctx, func(tx *sql.Tx) error {
		if err := expectOne(tx.ExecContext(ctx, `UPDATE accounts SET admin=true,disabled=false,api_key_hash=NULL WHERE username=$1`, user)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE owner=$1`, user)
		return err
	})
}
func expectOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
func RotateKey(ctx context.Context, db *DB, user string) (string, error) {
	key := "vq_" + randomID()
	err := expectOne(db.ExecContext(ctx, `UPDATE accounts SET api_key_hash=$1 WHERE username=$2 AND NOT disabled`, digest(key), user))
	if err != nil {
		return "", err
	}
	return key, nil
}

type loginGate struct {
	sync.Mutex
	next  time.Time
	count int
}

func (g *loginGate) allow() bool {
	g.Lock()
	defer g.Unlock()
	if time.Now().After(g.next) {
		g.next = time.Now().Add(time.Minute)
		g.count = 0
	}
	g.count++
	return g.count <= 20
}
func (a *App) login(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Username, Password string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if !a.throttle.allow() {
		return issue{429, "登录过于频繁，请稍后再试"}
	}
	var hash []byte
	var acc account
	ctx := r.Context()
	invalid := issue{401, "用户名或密码错误"}
	err := a.db.QueryRowContext(ctx, `SELECT username,admin,api_key_hash IS NOT NULL,password_hash FROM accounts WHERE username=$1 AND NOT disabled`, in.Username).Scan(&acc.Username, &acc.Admin, &acc.HasKey, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = bcrypt.GenerateFromPassword([]byte("no such account"), 12)
		return invalid
	}
	if err != nil {
		return err
	}
	if len(in.Password) > 72 || bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil {
		return invalid
	}
	token := randomID()
	err = expectOne(a.db.ExecContext(ctx, `INSERT INTO sessions(digest,owner,expires) SELECT $1,username,`+a.db.clock(86400)+` FROM accounts WHERE username=$2 AND password_hash=$3 AND NOT disabled`, digest(token), in.Username, hash))
	if err != nil {
		return err
	}
	a.cookie(w, token, 86400)
	return ok(w, acc)
}
func (a *App) cookie(w http.ResponseWriter, s string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "vq_session", Path: "/api", Value: s, HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func (a *App) authenticate(r *http.Request, sessionOnly bool) (account, error) {
	var acc account
	var row *sql.Row
	const fields = `SELECT username,admin,api_key_hash IS NOT NULL FROM accounts `
	if token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		if sessionOnly {
			return acc, unauthorized
		}
		row = a.db.QueryRowContext(r.Context(), fields+`WHERE api_key_hash=$1 AND NOT disabled`, digest(token))
	} else if c, e := r.Cookie("vq_session"); e == nil {
		row = a.db.QueryRowContext(r.Context(), fields+`JOIN sessions ON owner=username WHERE digest=$1 AND NOT disabled AND expires>`+a.db.clock(0), digest(c.Value))
	} else {
		return acc, unauthorized
	}
	err := row.Scan(&acc.Username, &acc.Admin, &acc.HasKey)
	if errors.Is(err, sql.ErrNoRows) {
		return acc, unauthorized
	}
	return acc, err
}
func (a *App) me(w http.ResponseWriter, r *http.Request) error {
	var acc account
	err := a.db.QueryRowContext(r.Context(), `SELECT username,admin,api_key_hash IS NOT NULL FROM accounts WHERE username=$1 AND NOT disabled`, r.PathValue("owner")).Scan(&acc.Username, &acc.Admin, &acc.HasKey)
	if err != nil {
		return err
	}
	return ok(w, acc)
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) error {
	if c, e := r.Cookie("vq_session"); e == nil {
		if _, err := a.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE digest=$1`, digest(c.Value)); err != nil {
			return err
		}
	}
	a.cookie(w, "", -1)
	return empty(w)
}
func (a *App) authenticateWorker(r *http.Request) error {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return unauthorized
	}
	hash := digest(token)
	// Explicitly configured shared token for pre-v0.1.0 nodes only.
	if a.workerHash != nil && subtle.ConstantTimeCompare(hash, a.workerHash) == 1 {
		return nil
	}
	var name string
	err := a.db.QueryRowContext(r.Context(), `SELECT name FROM worker_keys WHERE digest=$1`, hash).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	r.SetPathValue("worker", name)
	if id := r.PathValue("id"); id != "" {
		var allowed bool
		if err := a.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM jobs WHERE id=$1 AND node=$2 AND lease=$3)`, id, name, r.Header.Get("X-Lease")).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return lost
		}
	}
	return nil
}
