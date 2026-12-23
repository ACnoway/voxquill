package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ACnoway/voxquill/internal/server"
	"github.com/ACnoway/voxquill/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func env(key, fallback string) string {
	if s := os.Getenv(key); s != "" {
		return s
	}
	return fallback
}
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir := env("VQ_DATA", "data")
	db, err := server.Open(ctx, os.Getenv("DATABASE_URL"), dir)
	if err != nil {
		return err
	}
	defer db.Close()
	if len(os.Args) > 1 {
		if len(os.Args) == 3 {
			switch os.Args[1] {
			case "promote":
				return server.Promote(ctx, db, os.Args[2])
			case "passwd":
				scanner := bufio.NewScanner(os.Stdin)
				if !scanner.Scan() {
					return errors.New("provide password on stdin")
				}
				return server.SetPassword(ctx, db, os.Args[2], scanner.Bytes())
			case "api-key":
				key, err := server.RotateKey(ctx, db, os.Args[2])
				if err == nil {
					fmt.Println(key)
				}
				return err
			}
		}
		return errors.New("usage: voxquill-server [passwd USER | api-key USER | promote USER]")
	}
	app, err := server.New(db, dir, env("VQ_ORIGIN", "http://127.0.0.1:8090"), os.Getenv("VQ_WORKER_TOKEN"))
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: env("VQ_LISTEN", "127.0.0.1:8090"), Handler: app.Handler(web.Assets()), ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 5 * time.Minute, WriteTimeout: 15 * time.Minute, IdleTimeout: 90 * time.Second}
	go app.Maintain(ctx)
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
		close(done)
	}()
	log.Printf("VoxQuill listening on %s", srv.Addr)
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-done
		return nil
	}
	return err
}
