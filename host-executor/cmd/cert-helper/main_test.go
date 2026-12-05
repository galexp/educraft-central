package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequiresExplicitStagingConfiguration(t *testing.T) {
	t.Setenv("CERT_HELPER_SOCKET", "")
	if _, _, err := configuration(); err == nil {
		t.Fatal("expected missing socket to fail")
	}
}
func TestRejectsProductionCertificateRoot(t *testing.T) {
	root := t.TempDir()
	socketDir := filepath.Join(root, "socket")
	replayDir := filepath.Join(root, "replay")
	certDir := filepath.Join(root, "production")
	challengeDir := filepath.Join(root, "challenge")
	for _, dir := range []string{socketDir, replayDir, certDir, challengeDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CERT_HELPER_SOCKET", filepath.Join(socketDir, "helper.sock"))
	t.Setenv("CERT_HELPER_SIGNING_KEY", strings.Repeat("x", 32))
	t.Setenv("CERT_HELPER_STAGING", "true")
	t.Setenv("CERT_HELPER_CERT_ROOT", certDir)
	t.Setenv("CERT_HELPER_CHALLENGE_ROOT", challengeDir)
	t.Setenv("CERT_HELPER_REPLAY_DIR", replayDir)
	t.Setenv("CERT_HELPER_ALLOWED_DOMAINS", "test.educraft360.com")
	if _, _, err := configuration(); err == nil {
		t.Fatal("production certificate root accepted")
	}
}
