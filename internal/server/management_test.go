package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Runs against both engines before the queue tests, without a legacy token.
func checkManagement(t *testing.T, db *DB, dir, password string) {
	t.Helper()
	if !db.postgres {
		var mode string
		var fk int
		if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
			t.Fatal("WAL unavailable")
		}
		if err := db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
			t.Fatal("foreign keys disabled")
		}
	}
	app, err := New(db, dir, "https://test.invalid", "")
	if err != nil {
		t.Fatal(err)
	}
	h := app.Handler(nil)
	call := func(method, path string, cookie *http.Cookie, bearer, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, path, rec.Code, want)
		}
		return rec
	}
	getSecret := func(r *httptest.ResponseRecorder, key string) string {
		var values map[string]string
		if json.Unmarshal(r.Body.Bytes(), &values) != nil || len(values[key]) < 32 {
			t.Fatal("missing issued credential")
		}
		return values[key]
	}
	code, err := os.ReadFile(app.setupPath())
	if err != nil {
		t.Fatal(err)
	}
	if got := call("GET", "/api/setup", nil, "", "", 200).Body.String(); strings.TrimSpace(got) != `{"required":true}` {
		t.Fatal("invalid public setup response")
	}
	login := `{"username":"author","password":"` + password + `"}`
	call("POST", "/api/setup", nil, "", login, 403)
	setup := strings.TrimSuffix(login, "}") + `,"code":"` + strings.TrimSpace(string(code)) + `"}`
	call("POST", "/api/setup", nil, "", setup, 204)
	if _, err := os.Stat(app.setupPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("setup token was not removed")
	}
	call("POST", "/api/setup", nil, "", setup, 409)
	owner := call("POST", "/api/login", nil, "", login, 200).Result().Cookies()[0]
	userLogin := strings.Replace(login, "author", "other", 1)
	call("POST", "/api/admin/users", owner, "", userLogin, 204)
	user := call("POST", "/api/login", nil, "", userLogin, 200).Result().Cookies()[0]
	call("GET", "/api/admin/users", user, "", "", 403)
	call("GET", "/api/admin/users", owner, "", "", 200)
	call("PATCH", "/api/admin/users/author", owner, "", `{"disabled":true}`, 404)
	key := getSecret(call("POST", "/api/key", user, "", "", 200), "key")
	call("GET", "/api/me", nil, key, "", 200)
	call("POST", "/api/key", nil, key, "", 401)
	call("PATCH", "/api/admin/users/other", owner, "", `{"disabled":true}`, 204)
	call("GET", "/api/me", user, "", "", 401)
	call("GET", "/api/me", nil, key, "", 401)
	call("PATCH", "/api/admin/users/other", owner, "", `{"disabled":false}`, 204)
	call("GET", "/api/me", user, "", "", 401)
	call("GET", "/api/me", nil, key, "", 401)
	const path = "/api/admin/workers"
	token := getSecret(call("POST", path, owner, "", `{"name":"gpu"}`, 201), "token")
	const claim = `{"node":"gpu","models":["Base"]}`
	call("POST", "/worker/claim", nil, "", claim, 401)
	call("POST", "/worker/claim", nil, token, strings.Replace(claim, "gpu", "node2", 1), 403)
	call("POST", "/worker/claim", nil, token, claim, 204)
	list := call("GET", path, owner, "", "", 200).Body.String()
	if strings.Contains(list, token) || !strings.Contains(list, `"online":true`) {
		t.Fatal("worker status")
	}
	call("DELETE", path+"/gpu", owner, "", "", 204)
	call("POST", "/worker/claim", nil, token, claim, 401)
}
