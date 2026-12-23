package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

// SetPassword is an operator-only CLI action. Rotating the password also
// invalidates all previous browser sessions and API credentials.
func SetPassword(ctx context.Context, db *pgxpool.Pool, user string, password []byte) error {
	if !namePattern.MatchString(user) || len(password) < 12 || len(password) > 72 {
		return errors.New("username: 1-64 letters, digits, dot, dash, underscore; password: 12-72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword(password, 12)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO accounts(username,password_hash) VALUES($1,$2) ON CONFLICT(username) DO UPDATE SET password_hash=excluded.password_hash,api_key_hash=NULL`, user, hash)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE owner=$1`, user)
		return err
	})
}
func RotateKey(ctx context.Context, db *pgxpool.Pool, user string) (string, error) {
	key := "vq_" + randomID()
	tag, err := db.Exec(ctx, `UPDATE accounts SET api_key_hash=$1 WHERE username=$2`, digest(key), user)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", errors.New("unknown user")
	}
	return key, nil
}

// Small private installs: bound bcrypt work globally even behind a proxy.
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
	ctx := r.Context()
	err := a.db.QueryRow(ctx, "SELECT password_hash FROM accounts WHERE username=$1", in.Username).Scan(&hash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err != nil {
		_, _ = bcrypt.GenerateFromPassword([]byte("no such account"), 12)
		return issue{401, "用户名或密码错误"}
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil {
		return issue{401, "用户名或密码错误"}
	}
	token := randomID()
	tag, err := a.db.Exec(ctx, `INSERT INTO sessions(digest,owner,expires) SELECT $1,username,now()+interval '24 hours' FROM accounts WHERE username=$2 AND password_hash=$3`, digest(token), in.Username, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return unauthorized
	}
	a.cookie(w, token, 86400)
	return ok(w, map[string]string{"username": in.Username})
}
func (a *App) cookie(w http.ResponseWriter, s string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "vq_session", Path: "/api", Value: s, HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func (a *App) authenticate(r *http.Request) (string, error) {
	var user string
	var err error
	if token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); bearer {
		err = a.db.QueryRow(r.Context(), `SELECT username FROM accounts WHERE api_key_hash=$1`, digest(token)).Scan(&user)
	} else if c, e := r.Cookie("vq_session"); e == nil {
		err = a.db.QueryRow(r.Context(), `SELECT owner FROM sessions WHERE digest=$1 AND expires>now()`, digest(c.Value)).Scan(&user)
	} else {
		return "", unauthorized
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", unauthorized
	}
	return user, err
}
func (a *App) me(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]string{"username": r.PathValue("owner")})
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) error {
	if c, e := r.Cookie("vq_session"); e == nil {
		if _, err := a.db.Exec(r.Context(), `DELETE FROM sessions WHERE digest=$1`, digest(c.Value)); err != nil {
			return err
		}
	}
	a.cookie(w, "", -1)
	return empty(w)
}
