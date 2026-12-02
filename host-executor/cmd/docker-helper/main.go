package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/techknights/educraft360-central/host-executor/internal/dockerhelper"
)

func main() {
	c, err := dockerhelper.LoadServiceConfig()
	if err != nil {
		log.Fatal(err)
	}
	s, err := dockerhelper.NewService(c)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("docker helper listening on %s (read-only validation)", c.SocketPath)
	if err := s.Serve(ctx); err != nil {
		log.Fatal(err)
	}
}
