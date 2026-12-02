//go:build integration

package infra

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHostExecutorRealValidationAPI(t *testing.T) {
	_, thisFile, _, _ := runtime.Caller(0)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
	hostRoot := filepath.Join(repoRoot, "host-executor")
	root := t.TempDir()
	deployment := filepath.Join(root, "alpha")
	for _, p := range []string{filepath.Join(deployment, "storage"), filepath.Join(deployment, "bootstrap-cache")} {
		if err := os.MkdirAll(p, 0750); err != nil {
			t.Fatal(err)
		}
	}
	socketDir := "/tmp"
	if runtime.GOOS == "darwin" {
		socketDir = "/private/tmp"
	}
	socketDir, err := os.MkdirTemp(socketDir, "he-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "executor.sock")
	app := "registry/app@sha256:" + strings.Repeat("a", 64)
	web := "registry/web@sha256:" + strings.Repeat("b", 64)
	binary := filepath.Join(root, "host-executor")
	build := exec.Command("go", "build", "-o", binary, "./cmd/executor")
	build.Dir = hostRoot
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build host executor: %v\n%s", err, output)
	}
	cmd := exec.Command(binary)
	cmd.Dir = hostRoot
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.Env = append(os.Environ(), "HOST_EXECUTOR_SOCKET="+socket, "HOST_EXECUTOR_DEPLOYMENT_ROOT="+root, "HOST_EXECUTOR_ROUTING_NETWORK=educraft360-school-routing", "HOST_EXECUTOR_ALLOWED_UIDS="+strconv.Itoa(os.Getuid()), "HOST_EXECUTOR_ALLOWED_GIDS=", "HOST_EXECUTOR_APP_IMAGES="+app, "HOST_EXECUTOR_WEB_IMAGES="+web, "HOST_EXECUTOR_AUDIT_LOG="+filepath.Join(root, "audit.jsonl"), "HOST_EXECUTOR_SERVICE_USER=integration-executor")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	t.Cleanup(func() {
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			return
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			select {
			case <-waitDone:
			case <-time.After(2 * time.Second):
				t.Error("host executor process did not terminate")
			}
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(socket); err != nil {
		t.Fatal("host executor socket did not start")
	}
	spec := DeploymentSpec{ProjectName: "educraft-school-alpha", ProjectPrefix: TrustedProjectPrefix, AppImage: app, WebImage: web, PrivateNetwork: "educraft-school-alpha_private", RoutingNetwork: "educraft360-school-routing", WebAlias: "educraft-school-alpha-web", DeploymentRoot: root, DeploymentDir: deployment, ComposePath: filepath.Join(deployment, "compose.yml"), StoragePath: filepath.Join(deployment, "storage"), BootstrapPath: filepath.Join(deployment, "bootstrap-cache"), AppHealthCheck: "php artisan about --only=environment >/dev/null", WebHealthCheck: "wget -qO- http://127.0.0.1/health >/dev/null"}
	client, _ := NewHostExecutorClient(socket, 512, 1)
	if _, err := client.Validate(context.Background(), spec, "integration-req", "integration-idem"); err != nil {
		t.Fatal(err)
	}
}
