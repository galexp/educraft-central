//go:build linux

package fshelper

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testConfig(t *testing.T) (Config, string) {
	root := t.TempDir()
	return Config{Root: root, SocketPath: filepath.Join(root, "helper.sock"), AuditPath: filepath.Join(root, "audit.jsonl"), StatePath: filepath.Join(root, "state.json"), SigningKey: "test-key", KeyID: "active", ServiceUser: "test-helper", AllowedUIDs: map[uint32]bool{uint32(os.Getuid()): true}, PeerPolicy: "all", MaxConcurrent: 2, MaxPerMinute: 30}, root
}
func testRequest(c Config, root string) Request {
	r := Request{Version: 1, KeyID: "active", Nonce: "nonce-1", IdempotencyKey: "idem-1", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: "prepare_school_directory", ProjectName: "educraft-school-alpha", DeploymentSlug: "alpha"}
	r.PlanHash = PlanHash(r)
	return r
}
func TestOpenatPreparationAndManagedFile(t *testing.T) {
	c, root := testConfig(t)
	r := testRequest(c, root)
	signed, _ := Sign(r, []byte(c.SigningKey))
	if err := Verify(signed, c); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(root, r.ProjectName); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteManaged(root, r.ProjectName, ".env", "APP_KEY=test\n"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(root, r.ProjectName, ".env")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("managed file permissions: %v", err)
	}
}
func TestBoundedRollbackOnlyRemovesHelperOwnedEmptyTree(t *testing.T) {
	c, root := testConfig(t)
	r := testRequest(c, root)
	if _, err := Prepare(root, r.ProjectName); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(root, r.ProjectName); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, r.ProjectName)); !os.IsNotExist(err) {
		t.Fatal("rollback removed wrong tree or failed")
	}
}
func TestRejectsSymlinkAndTraversalTargets(t *testing.T) {
	c, root := testConfig(t)
	if err := os.Symlink(filepath.Join(root, "elsewhere"), filepath.Join(root, "educraft-school-alpha")); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(root, "educraft-school-alpha"); err == nil {
		t.Fatal("symlink school accepted")
	}
	r := testRequest(c, root)
	r.ProjectName = "educraft-school-../x"
	r.DeploymentSlug = "../x"
	if err := Verify(r, c); err == nil {
		t.Fatal("traversal identity accepted")
	}
}
func TestRejectsHardLinkedManagedFile(t *testing.T) {
	c, root := testConfig(t)
	r := testRequest(c, root)
	if _, err := Prepare(root, r.ProjectName); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, r.ProjectName, ".env")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "hardlink")
	if err := os.Link(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteManaged(root, r.ProjectName, ".env", "new"); err == nil {
		t.Fatal("hard-linked target accepted")
	}
}

func TestRejectsUnsafeOwnershipPermissionsAndParent(t *testing.T) {
	c, root := testConfig(t)
	r := testRequest(c, root)
	if _, err := Prepare(root, r.ProjectName); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, r.ProjectName, ".env")
	if err := os.WriteFile(target, []byte("old"), 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteManaged(root, r.ProjectName, ".env", "new"); err == nil {
		t.Fatal("group-readable target accepted")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(root, r.ProjectName, "storage-link")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteManaged(root, r.ProjectName, ".env", "new"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0770); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(root, r.ProjectName); err == nil {
		t.Fatal("group-writable parent accepted")
	}
}

func TestRollbackPreservesPreexistingDataAndMarkerOnFailure(t *testing.T) {
	c, root := testConfig(t)
	r := testRequest(c, root)
	if _, err := Prepare(root, r.ProjectName); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, r.ProjectName, "storage", "keep.txt")
	if err := os.WriteFile(data, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(root, r.ProjectName); err == nil {
		t.Fatal("rollback removed non-empty data")
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatal("pre-existing data was removed")
	}
	if _, err := os.Stat(filepath.Join(root, r.ProjectName, ".fs-helper-created")); err != nil {
		t.Fatal("ownership marker was removed after failed rollback")
	}
}
func TestDurableIdempotencyAndRecovery(t *testing.T) {
	c, root := testConfig(t)
	r := testRequest(c, root)
	s := &store{path: c.StatePath}
	if replay, err := s.begin(r); err != nil || replay {
		t.Fatal(err)
	}
	if replay, err := s.begin(r); err == nil && !replay {
		t.Fatal("nonce replay accepted")
	}
	r.Nonce = "nonce-2"
	if replay, err := s.begin(r); err == nil && !replay {
		t.Fatal("idempotency replay accepted")
	}
	if err := s.recover(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(c.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "recovered") {
		t.Fatal("recovery state missing")
	}
}
func TestConcurrentNonceRequests(t *testing.T) {
	c, root := testConfig(t)
	r := testRequest(c, root)
	s := &store{path: c.StatePath}
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.begin(r); errs <- err }()
	}
	wg.Wait()
	close(errs)
	count := 0
	for err := range errs {
		if err == nil {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one durable acceptance, got %d", count)
	}
}
