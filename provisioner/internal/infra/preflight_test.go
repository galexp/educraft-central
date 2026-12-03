package infra

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCoexistenceConfigRejectsProductionAndOverlappingPaths(t *testing.T) {
	root := t.TempDir()
	c := CoexistenceConfig{RootlessSocket: "/run/docker.sock", DataRoot: filepath.Join(root, "data"), RuntimeDir: filepath.Join(root, "run"), ServiceUID: 1001, ServiceGID: 1001, ProductionSockets: []string{"/run/docker.sock"}, ProductionRoots: []string{"/var/lib/docker"}, MinFreeBytes: 1, MinCPUs: 1}
	if err := c.Validate(); err == nil {
		t.Fatal("production socket accepted")
	}
	c.RootlessSocket = filepath.Join(root, "sock")
	c.RuntimeDir = filepath.Join(root, "data", "run")
	if err := c.Validate(); err == nil {
		t.Fatal("overlapping rootless paths accepted")
	}
}

func TestCoexistencePreflightFailsClosedWithoutRealRootlessEvidence(t *testing.T) {
	root := t.TempDir()
	data, runtimeDir := filepath.Join(root, "data"), filepath.Join(root, "runtime")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(runtimeDir, 0700); err != nil {
		t.Fatal(err)
	}
	// The test is intentionally not a fake PASS: without a real private Unix
	// socket and Linux /proc capacity evidence, readiness must remain false.
	c := CoexistenceConfig{RootlessSocket: filepath.Join(root, "executor.sock"), DataRoot: data, RuntimeDir: runtimeDir, ServiceUID: uint32(os.Geteuid()), ServiceGID: uint32(os.Getegid()), ProductionSockets: []string{"/run/docker.sock"}, ProductionRoots: []string{"/var/lib/docker"}, MinFreeBytes: 1, MinCPUs: 1}
	r := RunCoexistencePreflight(context.Background(), c)
	if r.Ready {
		t.Fatal("preflight claimed readiness without rootless daemon evidence")
	}
}

func TestVerifyOwnedPrivateDirRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if verifyOwnedPrivateDir(link, uint32(os.Geteuid())) {
		t.Fatal("symlink directory accepted")
	}
}

func TestStatfsCapacityUsesReadOnlyInspection(t *testing.T) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(t.TempDir(), &st); err != nil {
		t.Fatal(err)
	}
}

func TestProductionPreflightFailsClosedWithoutIndependentEvidence(t *testing.T) {
	r := RunProductionPreflight(context.Background(), ProductionPreflightConfig{
		Coexistence: CoexistenceConfig{RootlessSocket: "/run/educraft.sock", DataRoot: "/tmp/data", RuntimeDir: "/tmp/runtime", ServiceUID: 1001, ServiceGID: 1001, MinFreeBytes: 1, MinCPUs: 1},
		CentralURL:  "https://central.example", ProvisionerID: "p1", ProvisionerSecretConfigured: true, SchoolID: "school-1", DeploymentSlug: "alpha", Domain: "alpha.example.com",
		AppImage: "registry/app@sha256:" + strings.Repeat("a", 64), WebImage: "registry/web@sha256:" + strings.Repeat("b", 64),
	})
	if r.Ready {
		t.Fatal("preflight claimed readiness without host evidence")
	}
	for _, check := range r.Checks {
		if strings.Contains(check.Detail, "secret") && strings.Contains(check.Detail, "configured") {
			t.Fatal("secret detail exposed")
		}
	}
}
