package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) managementRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/setup", a.wrap(a.setupStatus, "public"))
	m.HandleFunc("POST /api/setup", a.wrap(a.setup, "public"))
	m.HandleFunc("POST /api/key", a.wrap(a.key, "session"))
	m.HandleFunc("DELETE /api/key", a.wrap(a.key, "session"))
	for route, fn := range map[string]endpoint{
		"GET /api/admin/users": a.users, "POST /api/admin/users": a.createUser, "PATCH /api/admin/users/{username}": a.updateUser,
		"GET /api/admin/workers": a.workers, "POST /api/admin/workers": a.createWorker, "DELETE /api/admin/workers/{name}": a.removeWorker,
	} {
		m.HandleFunc(route, a.wrap(fn, "admin"))
	}
}

const needsSetup = `SELECT NOT EXISTS(SELECT 1 FROM accounts)`

func (a *App) setupPath() string { return filepath.Join(a.dir, "setup-token") }
func (a *App) prepareSetup() error {
	ctx := context.Background()
	return a.db.write(ctx, func(tx *sql.Tx) error {
		if err := a.db.lockSetup(ctx, tx); err != nil {
			return err
		}
		var required bool
		if err := tx.QueryRowContext(ctx, needsSetup).Scan(&required); err != nil {
			return err
		}
		if !required {
			a.removeSetupFile()
			return nil
		}
		// A fresh code on cold start, never exposed to the web or written to logs.
		f, err := os.CreateTemp(a.dir, ".setup-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.WriteString(randomID() + "\n")
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err = os.Rename(f.Name(), a.setupPath()); err != nil {
			return err
		}
		log.Print("First run: use the private setup-token file in the data directory to create the administrator")
		return nil
	})
}
func (a *App) removeSetupFile() {
	if err := os.Remove(a.setupPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Print("remove stale setup-token manually")
	}
}
func (a *App) setupStatus(w http.ResponseWriter, r *http.Request) error {
	var required bool
	if err := a.db.QueryRowContext(r.Context(), needsSetup).Scan(&required); err != nil {
		return err
	}
	return ok(w, map[string]bool{"required": required})
}
func (a *App) setup(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Username, Password, Code string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	closed := issue{409, "初始化已完成，请刷新页面登录"}
	code, err := os.ReadFile(a.setupPath())
	if errors.Is(err, os.ErrNotExist) {
		return closed
	}
	if err != nil {
		return err
	}
	ref := strings.TrimSpace(string(code))
	if len(ref) != 48 || subtle.ConstantTimeCompare(digest(ref), digest(in.Code)) != 1 {
		return issue{403, "初始化码不正确，请从服务器读取当前初始化码"}
	}
	hash, err := passwordHash(in.Username, []byte(in.Password))
	if err != nil {
		return err
	}
	ctx := r.Context()
	err = a.db.write(ctx, func(tx *sql.Tx) error {
		if err := a.db.lockSetup(ctx, tx); err != nil {
			return err
		}
		err := expectOne(tx.ExecContext(ctx, `INSERT INTO accounts(username,password_hash,admin) SELECT $1,$2,true WHERE NOT EXISTS(SELECT 1 FROM accounts)`, in.Username, hash))
		if errors.Is(err, sql.ErrNoRows) {
			return closed
		}
		return err
	})
	if err != nil {
		return err
	}
	a.removeSetupFile()
	return empty(w)
}
func (a *App) key(w http.ResponseWriter, r *http.Request) error {
	user := r.PathValue("owner")
	if r.Method == http.MethodDelete {
		if _, err := a.db.ExecContext(r.Context(), `UPDATE accounts SET api_key_hash=NULL WHERE username=$1`, user); err != nil {
			return err
		}
		return empty(w)
	}
	key, err := RotateKey(r.Context(), a.db, user)
	if err != nil {
		return err
	}
	return ok(w, map[string]string{"key": key})
}
func (a *App) users(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), `SELECT username,admin,disabled FROM accounts ORDER BY admin DESC,username`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type user struct {
		Username string `json:"username"`
		Admin    bool   `json:"admin"`
		Disabled bool   `json:"disabled"`
	}
	out := []user{}
	for rows.Next() {
		var u user
		if err := rows.Scan(&u.Username, &u.Admin, &u.Disabled); err != nil {
			return err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, out)
}
func (a *App) createUser(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Username, Password string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	hash, err := passwordHash(in.Username, []byte(in.Password))
	if err != nil {
		return err
	}
	err = expectOne(a.db.ExecContext(r.Context(), `INSERT INTO accounts(username,password_hash) VALUES($1,$2) ON CONFLICT(username) DO NOTHING`, in.Username, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return issue{409, "用户名已存在"}
	}
	if err != nil {
		return err
	}
	return empty(w)
}
func (a *App) updateUser(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Disabled *bool
		Password *string
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if (in.Password == nil) == (in.Disabled == nil) {
		return bad("每次只能修改密码或账号状态")
	}
	username := r.PathValue("username")
	ctx := r.Context()
	var hash []byte
	if in.Password != nil {
		var err error
		hash, err = passwordHash(username, []byte(*in.Password))
		if err != nil {
			return err
		}
	}
	err := a.db.write(ctx, func(tx *sql.Tx) error {
		var err error
		if in.Password != nil {
			err = expectOne(tx.ExecContext(ctx, `UPDATE accounts SET password_hash=$1,api_key_hash=NULL WHERE username=$2 AND NOT admin`, hash, username))
		} else {
			err = expectOne(tx.ExecContext(ctx, `UPDATE accounts SET disabled=$1,api_key_hash=NULL WHERE username=$2 AND NOT admin`, *in.Disabled, username))
		}
		if err != nil {
			return err
		}
		if in.Disabled != nil && *in.Disabled {
			if _, err := tx.ExecContext(ctx, `UPDATE jobs SET state='cancelled',lease=NULL,deadline=NULL,stage='' WHERE owner=$1 AND state IN ('queued','running')`, username); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE owner=$1`, username)
		return err
	})
	if err != nil {
		return err
	}
	return empty(w)
}
func (a *App) workers(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), `SELECT k.name,COALESCE(n.seen>`+a.db.clock(-40)+`,false) FROM worker_keys k LEFT JOIN nodes n ON n.name=k.name ORDER BY k.name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type worker struct {
		Name   string `json:"name"`
		Online bool   `json:"online"`
	}
	out := []worker{}
	for rows.Next() {
		var v worker
		if err := rows.Scan(&v.Name, &v.Online); err != nil {
			return err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, out)
}
func (a *App) createWorker(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Name string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if !validName(in.Name) {
		return bad("节点名称无效")
	}
	token := "vqw_" + randomID()
	err := expectOne(a.db.ExecContext(r.Context(), `INSERT INTO worker_keys(name,digest) VALUES($1,$2) ON CONFLICT(name) DO NOTHING`, in.Name, digest(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return issue{409, "该节点已存在，请先撤销旧令牌"}
	}
	if err != nil {
		return err
	}
	return respond(w, 201, map[string]string{"token": token})
}
func (a *App) removeWorker(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	name := r.PathValue("name")
	err := a.db.write(ctx, func(tx *sql.Tx) error {
		if err := expectOne(tx.ExecContext(ctx, `DELETE FROM worker_keys WHERE name=$1`, name)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE jobs SET state='queued',node=NULL,lease=NULL,deadline=NULL,stage='' WHERE node=$1 AND state='running'`, name); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE name=$1`, name)
		return err
	})
	if err != nil {
		return err
	}
	return empty(w)
}
