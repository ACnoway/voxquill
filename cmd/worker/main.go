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
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "--cli" {
		args = args[1:]
	}
	if len(args) > 0 {
		if err := modelCommand(ctx, args); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := node.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
