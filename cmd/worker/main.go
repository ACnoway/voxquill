package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/ACnoway/voxquill/internal/node"
)

func main() {
	if desktop() {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := node.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
