//go:build linux

package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/config"
)

func linuxTestConfig(t *testing.T, allowedUID uint32) (config.Config, string) {
	t.Helper()
	root := t.TempDir()
	app := "registry/app@sha256:" + strings.Repeat("a", 64)
	web := "registry/web@sha256:" + strings.Repeat("b", 64)
	return config.Config{
		SocketPath:     filepath.Join(root, "executor.sock"),
		DeploymentRoot: root,
		RoutingNetwork: "educraft360-school-routing",
		AllowedUIDs:    map[uint32]bool{allowedUID: true},
		AppImages:      map[string]bool{app: true},
		WebImages:      map[string]bool{web: true},
		MaxMemoryMB:    512,
		MaxCPUs:        2,
		AuditLogPath:   filepath.Join(root, "audit.jsonl"),
		ServiceUser:    "test-executor",
		PeerPolicy:     "all",
	}, root
}

func startLinuxServer(t *testing.T, c config.Config) (context.CancelFunc, *http.Client) {
	t.Helper()
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan error, 1)
	go func() { ready <- s.Serve(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, dialErr := net.DialTimeout("unix", c.SocketPath, 50*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(c.SocketPath); err != nil {
		cancel()
		t.Fatalf("socket did not start: %v", err)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(_ context.Context, _, _ string) (net.Conn, error) { return net.Dial("unix", c.SocketPath) }}, Timeout: 2 * time.Second}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-ready:
			if err != nil {
				t.Errorf("server stopped: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("server did not stop")
		}
	})
	return cancel, client
}

func TestLinuxSOPEERCREDAuthorization(t *testing.T) {
	uid := uint32(os.Getuid())
	c, _ := linuxTestConfig(t, uid)
	_, client := startLinuxServer(t, c)
	res, err := client.Get("http://unix/v1/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("authorized client status %d", res.StatusCode)
	}

	deniedConfig, _ := linuxTestConfig(t, uid+1)
	_, deniedClient := startLinuxServer(t, deniedConfig)
	denied, err := deniedClient.Get("http://unix/v1/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer denied.Body.Close()
	if denied.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized client status %d", denied.StatusCode)
	}
}

func TestLinuxSocketPermissionsAndStaleHandling(t *testing.T) {
	c, root := linuxTestConfig(t, uint32(os.Getuid()))
	_, client := startLinuxServer(t, c)
	res, err := client.Get("http://unix/v1/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	info, err := os.Stat(c.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0660 {
		t.Fatalf("socket mode %o, want 660", info.Mode().Perm())
	}
	stale := filepath.Join(root, "stale.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	_ = os.Chmod(stale, 0600)
	if err := prepareSocketPath(stale); err != nil {
		t.Fatalf("stale socket was not safely removed: %v", err)
	}
}

func TestLinuxConcurrentRequests(t *testing.T) {
	c, _ := linuxTestConfig(t, uint32(os.Getuid()))
	_, client := startLinuxServer(t, c)
	const count = 24
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := client.Get("http://unix/v1/healthz")
			if err != nil {
				errs <- err
				return
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("status %d", res.StatusCode)
				return
			}
			_, _ = io.Copy(io.Discard, res.Body)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
