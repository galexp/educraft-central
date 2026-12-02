package server

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/techknights/educraft360-central/host-executor/internal/auth"
	"github.com/techknights/educraft360-central/host-executor/internal/config"
	"github.com/techknights/educraft360-central/host-executor/internal/executor"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandlerAuthAndValidation(t *testing.T) {
	root := t.TempDir()
	c := config.Config{SocketPath: "/tmp/x.sock", DeploymentRoot: root, RoutingNetwork: "routing", AllowedUIDs: map[uint32]bool{42: true}, AppImages: map[string]bool{"app@sha256:" + strings.Repeat("a", 64): true}, WebImages: map[string]bool{"web@sha256:" + strings.Repeat("b", 64): true}, MaxMemoryMB: 512, MaxCPUs: 2, AuditLogPath: filepath.Join(root, "audit"), ServiceUser: "educraft-executor", PeerPolicy: "all"}
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/v1/healthz", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated status %d", w.Code)
	}
	r = httptest.NewRequest("GET", "/v1/healthz", nil).WithContext(auth.WithCredentials(context.Background(), auth.Credentials{UID: 42}))
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	_ = json.NewEncoder(bytes.NewBuffer(nil))
	_ = executor.DeploymentRequest{}
}

func TestRejectsTrailingUnknownAndOversizedJSON(t *testing.T) {
	root := t.TempDir()
	c := config.Config{SocketPath: "/tmp/x.sock", DeploymentRoot: root, RoutingNetwork: "routing", AllowedUIDs: map[uint32]bool{42: true}, AppImages: map[string]bool{"app@sha256:" + strings.Repeat("a", 64): true}, WebImages: map[string]bool{"web@sha256:" + strings.Repeat("b", 64): true}, MaxMemoryMB: 512, MaxCPUs: 2, AuditLogPath: filepath.Join(root, "audit"), ServiceUser: "educraft-executor", PeerPolicy: "all"}
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithCredentials(context.Background(), auth.Credentials{UID: 42})
	call := func(body io.Reader) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/deployments/validate", body).WithContext(ctx)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	if w := call(strings.NewReader(`{} {}`)); w.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON status %d", w.Code)
	}
	if w := call(strings.NewReader(`{"operation":"validate_deployment","unknown":true}`)); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status %d", w.Code)
	}
	if w := call(bytes.NewReader(bytes.Repeat([]byte{'x'}, 65<<10))); w.Code != http.StatusBadRequest && w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status %d", w.Code)
	}
	if w := call(strings.NewReader(`{"request_id":"bad id","idempotency_key":"i","operation":"validate_deployment"}`)); w.Code != http.StatusBadRequest {
		t.Fatalf("unsafe request ID status %d", w.Code)
	}
}

func TestSocketLifecycleRejectsHijackAndUnsafeTargets(t *testing.T) {
	dir, err := os.MkdirTemp("/private/tmp", "he-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	regular := filepath.Join(dir, "executor.sock")
	if err := os.WriteFile(regular, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareSocketPath(regular); err == nil {
		t.Fatal("regular file accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	if err := prepareSocketPath(link); err == nil {
		t.Fatal("symlink accepted")
	}
	active := filepath.Join(dir, "active.sock")
	_ = os.Remove(active)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: active, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_ = os.Chmod(active, 0600)
	if err := prepareSocketPath(active); err == nil {
		t.Fatal("active listener replaced")
	}
	stale := filepath.Join(dir, "stale.sock")
	_ = os.Remove(stale)
	st, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	_ = os.Chmod(stale, 0600)
	if err := prepareSocketPath(stale); err != nil {
		t.Fatalf("stale socket not handled: %v", err)
	}
}
