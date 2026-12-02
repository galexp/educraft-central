package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func executorSpec(t *testing.T) DeploymentSpec {
	root := t.TempDir()
	project := "educraft-school-alpha"
	return DeploymentSpec{ProjectName: project, ProjectPrefix: TrustedProjectPrefix, AppImage: "registry/app@sha256:" + strings.Repeat("a", 64), WebImage: "registry/web@sha256:" + strings.Repeat("b", 64), PrivateNetwork: project + "_private", RoutingNetwork: "educraft360-school-routing", WebAlias: project + "-web", DeploymentRoot: root, DeploymentDir: filepath.Join(root, "alpha"), ComposePath: filepath.Join(root, "alpha", "compose.yml"), StoragePath: filepath.Join(root, "alpha", "storage"), BootstrapPath: filepath.Join(root, "alpha", "bootstrap-cache"), AppHealthCheck: "php artisan about --only=environment >/dev/null", WebHealthCheck: "wget -qO- http://127.0.0.1/health >/dev/null"}
}
func startUnixHTTP(t *testing.T, handler http.Handler) string {
	t.Helper()
	path := fmt.Sprintf("/tmp/educraft-provisioner-%d.sock", time.Now().UnixNano())
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return path
}
func TestHostExecutorClientMapsSpecAndValidatesResponse(t *testing.T) {
	spec := executorSpec(t)
	var got HostExecutorRequest
	socket := startUnixHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/deployments/validate" {
			t.Errorf("unexpected request")
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(HostExecutorResponse{RequestID: "req-1", Valid: true, DryRun: true, Plan: HostExecutorPlan{RequestID: "req-1", IdempotencyKey: "idem-1", ProjectName: spec.ProjectName, PrivateNetwork: spec.PrivateNetwork, WebAlias: spec.WebAlias, DeploymentDir: spec.DeploymentDir, ComposePath: spec.ComposePath, AppImage: spec.AppImage, WebImage: spec.WebImage, RoutingNetwork: spec.RoutingNetwork, MemoryMB: 512, CPUs: 1, DryRun: true, ValidatedAt: time.Now().UTC()}})
	}))
	c, err := NewHostExecutorClient(socket, 512, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Validate(context.Background(), spec, "req-1", "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	if out.Plan.ProjectName != spec.ProjectName || got.Operation != "validate_deployment" {
		t.Fatalf("invalid response/request mapping: %+v %+v", out, got)
	}
	if got.ProjectName != spec.ProjectName || got.DeploymentRoot != spec.DeploymentRoot {
		t.Fatalf("request mapping failed: %+v", got)
	}
}
func TestHostExecutorClientRejectsUnavailableMalformedAndUnauthorized(t *testing.T) {
	spec := executorSpec(t)
	var c *HostExecutorClient
	var err error
	if _, err := NewHostExecutorClient(filepath.Join(t.TempDir(), "missing.sock"), 1, 1); err == nil {
		t.Fatal("missing socket accepted")
	}
	socket := startUnixHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"forbidden"}`))
	}))
	c, err = NewHostExecutorClient(socket, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Validate(context.Background(), spec, "req-1", "idem-1"); err != ErrExecutorUnauthorized {
		t.Fatalf("unauthorized error: %v", err)
	}
	socket = startUnixHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"valid":true}{"trailing":true}`))
	}))
	c, _ = NewHostExecutorClient(socket, 1, 1)
	if _, err = c.Validate(context.Background(), spec, "req-1", "idem-1"); err == nil {
		t.Fatal("trailing response accepted")
	}
}

func TestHostExecutorClientRejectsAlteredPlanAndSocketTypes(t *testing.T) {
	spec := executorSpec(t)
	regular := filepath.Join(t.TempDir(), "not-socket")
	if err := os.WriteFile(regular, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHostExecutorClient(regular, 1, 1); err == nil {
		t.Fatal("regular socket path accepted")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHostExecutorClient(link, 1, 1); err == nil {
		t.Fatal("symlink socket path accepted")
	}
	socket := startUnixHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(HostExecutorResponse{RequestID: "req-1", Valid: true, DryRun: true, Plan: HostExecutorPlan{RequestID: "req-1", IdempotencyKey: "idem-1", ProjectName: spec.ProjectName, PrivateNetwork: "wrong", WebAlias: spec.WebAlias, DeploymentDir: spec.DeploymentDir, ComposePath: spec.ComposePath, AppImage: spec.AppImage, WebImage: spec.WebImage, RoutingNetwork: spec.RoutingNetwork, MemoryMB: 1, CPUs: 1, DryRun: true, ValidatedAt: time.Now().UTC()}})
	}))
	c, _ := NewHostExecutorClient(socket, 1, 1)
	if _, err := c.Validate(context.Background(), spec, "req-1", "idem-1"); err == nil {
		t.Fatal("altered deployment plan accepted")
	}
}

func TestHostExecutorClientRejectsOversizedResponse(t *testing.T) {
	spec := executorSpec(t)
	socket := startUnixHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"valid":true,"dry_run":true,"request_id":"req-1","plan":{}` + strings.Repeat(" ", 128<<10)))
	}))
	c, _ := NewHostExecutorClient(socket, 1, 1)
	if _, err := c.Validate(context.Background(), spec, "req-1", "idem-1"); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("oversized response result: %v", err)
	}
}
func TestHostExecutorClientTimeoutAndIDs(t *testing.T) {
	spec := executorSpec(t)
	socket := startUnixHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(100 * time.Millisecond) }))
	c, _ := NewHostExecutorClient(socket, 1, 1)
	c.RequestTimeout = 10 * time.Millisecond
	if _, err := c.Validate(context.Background(), spec, "bad id", "idem"); err == nil {
		t.Fatal("unsafe ID accepted")
	}
	if _, err := c.Validate(context.Background(), spec, "req", "idem"); err == nil {
		t.Fatal("timeout accepted")
	}
}
