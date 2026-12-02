package executor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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
	e.Config.MaxConcurrentOperations = 12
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

func TestSignedEnvelopeReplayAndConflictingIdempotency(t *testing.T) {
	e := testExecutor(t)
	e.Config.OperationSigningKey = "test-signing-key"
	r := request(e.Config.DeploymentRoot)
	hash, err := PlanHash(r)
	if err != nil {
		t.Fatal(err)
	}
	env, err := SignEnvelope(OperationEnvelope{Version: 1, KeyID: "active", Nonce: "nonce-1", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: "validate_deployment", PlanHash: hash, Request: r}, []byte(e.Config.OperationSigningKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ValidateEnvelope(env); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ValidateEnvelope(env); err == nil {
		t.Fatal("envelope replay accepted")
	}
	bad := r
	bad.DeploymentDir = filepath.Join(e.Config.DeploymentRoot, "other")
	bad.ComposePath = filepath.Join(bad.DeploymentDir, "compose.yml")
	bad.StoragePath = filepath.Join(bad.DeploymentDir, "storage")
	bad.BootstrapPath = filepath.Join(bad.DeploymentDir, "bootstrap-cache")
	if _, err := e.Validate(bad); err == nil {
		t.Fatal("conflicting idempotency request accepted")
	}
	badEnv := env
	badEnv.Nonce = "nonce-2"
	badEnv.Signature = "00"
	if _, err := e.ValidateEnvelope(badEnv); err == nil {
		t.Fatal("invalid signature accepted")
	}
	future := env
	future.Nonce = "nonce-future"
	future.ExpiresAt = time.Now().UTC().Add(time.Hour)
	future, _ = SignEnvelope(future, []byte(e.Config.OperationSigningKey))
	if _, err := e.ValidateEnvelope(future); err == nil {
		t.Fatal("long-lived envelope accepted")
	}
}

func TestRestartRecoveryMarksIncompleteOperation(t *testing.T) {
	e := testExecutor(t)
	r := request(e.Config.DeploymentRoot)
	hash, _ := PlanHash(r)
	if _, err := e.ensureStore().Begin(r, hash, "nonce-recovery"); err != nil {
		t.Fatal(err)
	}
	e2 := &Executor{Config: e.Config}
	if err := e2.Recover(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(e2.ensureStore().path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), string(StateRecovered)) {
		t.Fatalf("recovery state missing: %s", data)
	}
}

func TestCorruptStateFailsClosedWithoutOverwrite(t *testing.T) {
	e := testExecutor(t)
	path := filepath.Join(e.Config.DeploymentRoot, "state.json")
	e.Config.StatePath = path
	original := []byte("{truncated")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.Recover(); err == nil {
		t.Fatal("corrupt state accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Fatal("corrupt state was overwritten")
	}
}

func TestConcurrentDurableIdempotency(t *testing.T) {
	e := testExecutor(t)
	e.Config.MaxConcurrentOperations = 12
	r := request(e.Config.DeploymentRoot)
	const n = 12
	results := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := e.Validate(r)
			if err == nil && p.ProjectName != "educraft-school-school" {
				err = fmt.Errorf("wrong plan")
			}
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
}
