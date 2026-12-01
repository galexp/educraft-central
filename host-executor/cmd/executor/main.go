package main

import (
	"context"
	"log"

	"github.com/techknights/educraft360-central/host-executor/internal/config"
	"github.com/techknights/educraft360-central/host-executor/internal/server"
)

func main() {
	c, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	s, err := server.New(c)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	log.Printf("host executor listening on %s (dry-run only)", c.SocketPath)
	if err := s.Serve(ctx); err != nil {
		log.Fatal(err)
	}
}
