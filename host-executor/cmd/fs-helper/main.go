package main

import (
	"context"
	"github.com/techknights/educraft360-central/host-executor/internal/fshelper"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	c := fshelper.Config{SocketPath: os.Getenv("FS_HELPER_SOCKET"), Root: os.Getenv("FS_HELPER_ROOT"), AuditPath: os.Getenv("FS_HELPER_AUDIT"), StatePath: os.Getenv("FS_HELPER_STATE"), SigningKey: os.Getenv("FS_HELPER_SIGNING_KEY"), KeyID: os.Getenv("FS_HELPER_SIGNING_KEY_ID"), ServiceUser: os.Getenv("FS_HELPER_SERVICE_USER"), PeerPolicy: "all", MaxConcurrent: 2, MaxPerMinute: 30}
	s, e := fshelper.New(c)
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e = s.Serve(ctx); e != nil {
		log.Fatal(e)
	}
}
