package infra

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type dockerRunner struct{ calls [][]string }

func (r *dockerRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return nil, nil
}
func TestVerifyHealthyContainers(t *testing.T) {
	data, _ := json.Marshal([]ContainerHealth{{Service: "app", State: "running", Health: "healthy"}, {Service: "web", State: "running", Health: "unhealthy"}})
	if err := VerifyHealthyContainers(data, "app", "web"); err == nil {
		t.Fatal("unhealthy container accepted")
	}
	if err := VerifyHealthyContainers([]byte("not yaml or json"), "app"); err == nil {
		t.Fatal("malformed health response accepted")
	}
}
func TestComposeRejectsUnsafeSpecs(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "storage"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bootstrap-cache"), 0750); err != nil {
		t.Fatal(err)
	}
	app := "registry/app@sha256:" + strings.Repeat("a", 64)
	web := "registry/web@sha256:" + strings.Repeat("b", 64)
	spec := DeploymentSpec{ProjectName: "educraft-school-alpha", ProjectPrefix: "educraft-school-", AppImage: app, WebImage: web, PrivateNetwork: "educraft-school-alpha_private", RoutingNetwork: "educraft360-school-routing", WebAlias: "educraft-school-alpha-web", DeploymentRoot: dir, DeploymentDir: dir, ComposePath: filepath.Join(dir, "compose.yml"), StoragePath: filepath.Join(dir, "storage"), BootstrapPath: filepath.Join(dir, "bootstrap-cache"), Domain: "https://alpha.example.com", AppHealthCheck: "php artisan about --only=environment >/dev/null", WebHealthCheck: "wget -qO- http://127.0.0.1/health >/dev/null"}
	compose, _ := RenderCompose(spec)
	if strings.Contains(string(compose), "name: "+spec.RoutingNetwork) || strings.Contains(string(compose), "routing:") {
		t.Fatal("school compose must not attach to a shared routing Docker network")
	}
	_ = os.WriteFile(spec.ComposePath, compose, 0600)
	d := ComposeDocker{Runner: &dockerRunner{}, AllowedNetworks: []string{spec.PrivateNetwork, spec.RoutingNetwork}, AllowedImages: []string{app, web}, ApprovedRoutingNetwork: spec.RoutingNetwork}
	if err := d.ReconcileCompose(context.Background(), DeploymentSpec{ProjectName: "other"}, []byte("safe")); err == nil {
		t.Fatal("unapproved project accepted")
	}
	if err := d.ReconcileCompose(context.Background(), spec, []byte("privileged: true")); err == nil {
		t.Fatal("untrusted compose accepted")
	}
	if err := d.ReconcileCompose(context.Background(), spec, compose); err != nil {
		t.Fatal(err)
	}
}

func TestValidateSpecFailsClosedForAllowlistAndDerivedIdentity(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "storage"), 0750)
	_ = os.MkdirAll(filepath.Join(dir, "bootstrap-cache"), 0750)
	app := "registry/app@sha256:" + strings.Repeat("a", 64)
	web := "registry/web@sha256:" + strings.Repeat("b", 64)
	spec := DeploymentSpec{ProjectName: "educraft-school-alpha", ProjectPrefix: TrustedProjectPrefix, AppImage: app, WebImage: web, PrivateNetwork: "educraft-school-alpha_private", RoutingNetwork: "educraft360-school-routing", WebAlias: "educraft-school-alpha-web", DeploymentRoot: dir, DeploymentDir: dir, ComposePath: filepath.Join(dir, "compose.yml"), StoragePath: filepath.Join(dir, "storage"), BootstrapPath: filepath.Join(dir, "bootstrap-cache"), AppHealthCheck: "php artisan about --only=environment >/dev/null", WebHealthCheck: "wget -qO- http://127.0.0.1/health >/dev/null"}
	base := ComposeDocker{AllowedImages: []string{app, web}, AllowedNetworks: []string{spec.PrivateNetwork, spec.RoutingNetwork}, ApprovedRoutingNetwork: spec.RoutingNetwork}
	if err := base.ValidateSpec(spec); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
	bad := base
	bad.AllowedImages = []string{app}
	if err := bad.ValidateSpec(spec); err == nil {
		t.Fatal("incomplete image allowlist accepted")
	}
	bad = base
	bad.AllowedNetworks = []string{spec.PrivateNetwork, "educraft-docker_app-network"}
	if err := bad.ValidateSpec(spec); err == nil {
		t.Fatal("unexpected network allowlist accepted")
	}
	bad = base
	bad.ApprovedRoutingNetwork = "educraft-docker_app-network"
	if err := bad.ValidateSpec(spec); err == nil {
		t.Fatal("production network accepted")
	}
	badSpec := spec
	badSpec.PrivateNetwork = "other_private"
	if err := base.ValidateSpec(badSpec); err == nil {
		t.Fatal("caller-supplied derived network accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	badSpec = spec
	badSpec.DeploymentDir = filepath.Join(link, "alpha")
	badSpec.ComposePath = filepath.Join(badSpec.DeploymentDir, "compose.yml")
	badSpec.StoragePath = filepath.Join(badSpec.DeploymentDir, "storage")
	badSpec.BootstrapPath = filepath.Join(badSpec.DeploymentDir, "bootstrap-cache")
	if err := base.ValidateSpec(badSpec); err == nil {
		t.Fatal("parent symlink accepted")
	}
}

func TestVerifyHealthyContainersRequiresExactlyOneRunningHealthyPerService(t *testing.T) {
	valid, _ := json.Marshal([]ContainerHealth{{Service: "app", State: "running", Health: "healthy"}, {Service: "web", State: "running", Health: "healthy"}})
	if err := VerifyHealthyContainers(valid, "app", "web"); err != nil {
		t.Fatal(err)
	}
	duplicate, _ := json.Marshal([]ContainerHealth{{Service: "app", State: "running", Health: "healthy"}, {Service: "app", State: "running", Health: "healthy"}})
	if err := VerifyHealthyContainers(duplicate, "app", "web"); err == nil {
		t.Fatal("duplicate service accepted")
	}
	extra, _ := json.Marshal([]ContainerHealth{{Service: "app", State: "running", Health: "healthy"}, {Service: "web", State: "running", Health: "healthy"}, {Service: "worker", State: "running", Health: "healthy"}})
	if err := VerifyHealthyContainers(extra, "app", "web"); err == nil {
		t.Fatal("extra container accepted")
	}
}

func TestReadSchoolEnvRejectsDuplicateAndUnapprovedEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	valid := "APP_KEY=k\nDB_DATABASE=d\nDB_USERNAME=u\nDB_PASSWORD=p\n"
	if err := os.WriteFile(path, []byte(valid+"APP_KEY=duplicate\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSchoolEnv(path); err == nil {
		t.Fatal("duplicate environment key accepted")
	}
	if err := os.WriteFile(path, []byte(valid+"SECRET_EXTRA=x\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSchoolEnv(path); err == nil {
		t.Fatal("unapproved environment key accepted")
	}
}

func TestHostExecutorDockerRequiresSignedBoundary(t *testing.T) {
	if _, err := NewHostExecutorDocker(filepath.Join(t.TempDir(), "helper.sock"), nil, time.Second); err == nil {
		t.Fatal("Host Executor Docker client accepted missing signer")
	}
}
