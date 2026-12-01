package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/techknights/educraft360-central/host-executor/internal/config"
)

func testExecutor(t *testing.T) *Executor {
	t.Helper()
	root := t.TempDir()
	for _, p := range []string{"school/storage", "school/bootstrap-cache"} {
		if err := os.MkdirAll(filepath.Join(root, p), 0750); err != nil {
			t.Fatal(err)
		}
	}
	app := "registry/app@sha256:" + strings.Repeat("a", 64)
	web := "registry/web@sha256:" + strings.Repeat("b", 64)
	c := config.Config{DeploymentRoot: root, RoutingNetwork: "routing", AllowedUIDs: map[uint32]bool{1: true}, AppImages: map[string]bool{app: true}, WebImages: map[string]bool{web: true}, MaxMemoryMB: 512, MaxCPUs: 2, SocketPath: "/tmp/x.sock", AuditLogPath: filepath.Join(root, "audit"), ServiceUser: "educraft-executor"}
	return &Executor{Config: c}
}
func request(root string) DeploymentRequest {
	return DeploymentRequest{RequestID: "r1", IdempotencyKey: "i1", Operation: "validate_deployment", ProjectName: "educraft-school-school", DeploymentSlug: "school", AppImage: "registry/app@sha256:" + strings.Repeat("a", 64), WebImage: "registry/web@sha256:" + strings.Repeat("b", 64), RoutingNetwork: "routing", DeploymentRoot: root, DeploymentDir: filepath.Join(root, "school"), ComposePath: filepath.Join(root, "school", "compose.yml"), StoragePath: filepath.Join(root, "school", "storage"), BootstrapPath: filepath.Join(root, "school", "bootstrap-cache"), MemoryMB: 128, CPUs: 1}
}
func TestValidateAndIdempotency(t *testing.T) {
	e := testExecutor(t)
	r := request(e.Config.DeploymentRoot)
	p, err := e.Validate(r)
	if err != nil {
		t.Fatal(err)
	}
	if !p.DryRun || p.PrivateNetwork != "educraft-school-school_private" {
		t.Fatalf("bad plan: %+v", p)
	}
	p2, err := e.Validate(r)
	if err != nil || p2.ValidatedAt != p.ValidatedAt {
		t.Fatal("idempotency did not replay")
	}
	r.ProjectName = "educraft-school-other"
	if _, err = e.Validate(r); err == nil {
		t.Fatal("identity mutation accepted")
	}
}
func TestRejectsUnsafeRequests(t *testing.T) {
	e := testExecutor(t)
	r := request(e.Config.DeploymentRoot)
	for name, mut := range map[string]func(*DeploymentRequest){"network": func(x *DeploymentRequest) { x.RoutingNetwork = "educraft-docker_app-network" }, "image": func(x *DeploymentRequest) { x.AppImage = "registry/app:latest" }, "operation": func(x *DeploymentRequest) { x.Operation = "shell" }} {
		t.Run(name, func(t *testing.T) {
			x := r
			mut(&x)
			x.IdempotencyKey = name
			if _, err := e.Validate(x); err == nil {
				t.Fatal("unsafe request accepted")
			}
		})
	}
}
