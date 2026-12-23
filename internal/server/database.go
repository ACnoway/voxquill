package server

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var postgresSchema string

//go:embed sqlite.sql
var sqliteSchema string

// DB owns one pool. Empty DATABASE_URL selects a local SQLite file; a failed
// PostgreSQL connection must never silently start a second, empty installation.
type DB struct {
	*sql.DB
	postgres bool
}

func Open(ctx context.Context, dsn, dir string) (*DB, error) {
	pg := dsn != ""
	driver := "pgx"
	if !pg {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		file, err := filepath.Abs(filepath.Join(dir, "voxquill.db"))
		if err != nil {
			return nil, err
		}
		path := filepath.ToSlash(file)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		u := url.URL{Scheme: "file", Path: path}
		dsn = u.String() + "?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_txlock=immediate"
		driver = "sqlite"
	}
	pool, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	db := &DB{pool, pg}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if !pg {
		var mode string
		err = db.QueryRowContext(c, `PRAGMA journal_mode=WAL`).Scan(&mode)
		if err == nil && mode != "wal" {
			err = errors.New("SQLite requires a local filesystem supporting WAL")
		}
	} else if err = db.PingContext(c); err != nil {
		err = errors.New("PostgreSQL unavailable; check DATABASE_URL")
	}
	if err == nil {
		err = db.write(c, func(tx *sql.Tx) error {
			if err := db.lockSetup(c, tx); err != nil {
				return err
			}
			if _, err := tx.ExecContext(c, `CREATE TABLE IF NOT EXISTS vq_migrations(version integer PRIMARY KEY)`); err != nil {
				return err
			}
			var version int
			if err := tx.QueryRowContext(c, `SELECT COALESCE(max(version),0) FROM vq_migrations`).Scan(&version); err != nil {
				return err
			}
			if version > 1 {
				return errors.New("database is newer than this server")
			}
			if version == 0 {
				schema := sqliteSchema
				if pg {
					schema = postgresSchema
				}
				if _, err := tx.ExecContext(c, schema); err != nil {
					return err
				}
				if _, err := tx.ExecContext(c, `INSERT INTO vq_migrations(version) VALUES(1)`); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	return db, nil
}

func (db *DB) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// SQLite takes the writer lock at BEGIN IMMEDIATE. PostgreSQL needs an
// explicit lock to serialize initialization before an account row exists.
func (db *DB) lockSetup(ctx context.Context, tx *sql.Tx) error {
	if !db.postgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(83677218)")
	return err
}
func (db *DB) clock(seconds int) string {
	if db.postgres {
		return fmt.Sprintf("(clock_timestamp() + interval '%d seconds')", seconds)
	}
	return fmt.Sprintf("datetime('now','%+d seconds')", seconds)
}
