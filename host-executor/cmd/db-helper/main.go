package main

import (
	"context"
	"github.com/techknights/educraft360-central/host-executor/internal/dbhelper"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
)

func main() {
	c := dbhelper.Config{SocketPath: os.Getenv("DB_HELPER_SOCKET"), AuditPath: os.Getenv("DB_HELPER_AUDIT"), StatePath: os.Getenv("DB_HELPER_STATE"), SigningKey: os.Getenv("DB_HELPER_SIGNING_KEY"), KeyID: os.Getenv("DB_HELPER_SIGNING_KEY_ID"), ServiceUser: os.Getenv("DB_HELPER_SERVICE_USER"), DSN: os.Getenv("DB_HELPER_DSN"), AllowedUIDs: parseIDs(os.Getenv("DB_HELPER_ALLOWED_UIDS")), AllowedGIDs: parseIDs(os.Getenv("DB_HELPER_ALLOWED_GIDS")), PeerPolicy: envPolicy(), MaxConcurrent: 2, MaxPerMinute: 30, ApplyEnabled: envBool("DB_HELPER_APPLY_ENABLED")}
	if root := strings.TrimSpace(os.Getenv("DB_HELPER_CREDENTIAL_ROOT")); root != "" {
		c.CredentialHandoff = dbhelper.FileHandoff{Root: root}
	}
	s, e := dbhelper.New(c)
	if e != nil {
		log.Fatal(e)
	}
	defer s.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e = s.Serve(ctx); e != nil {
		log.Fatal(e)
	}
}
func envBool(k string) bool { v, _ := strconv.ParseBool(os.Getenv(k)); return v }
func envPolicy() string {
	if v := os.Getenv("DB_HELPER_PEER_POLICY"); v == "any" {
		return v
	}
	return "all"
}
func parseIDs(v string) map[uint32]bool {
	out := map[uint32]bool{}
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, e := strconv.ParseUint(part, 10, 32)
		if e == nil {
			out[uint32(n)] = true
		}
	}
	return out
}
