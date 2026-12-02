//go:build linux

package dockerhelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func linuxSecureRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestLinuxDescriptorStateRejectsSymlinkParentAndFile(t *testing.T) {
	root := linuxSecureRoot(t)
	if err := os.Mkdir(filepath.Join(root, "state"), 0750); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "state", "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := readStateFile(filepath.Join(root, "state", "link", "state.json")); err == nil {
		t.Fatal("symlink parent accepted")
	}
	path := filepath.Join(root, "state", "state.json")
	if err := os.Symlink(filepath.Join(outside, "state.json"), path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := readStateFile(path); err == nil {
		t.Fatal("symlink state file accepted")
	}
}

func TestLinuxDescriptorStateRejectsHardLinksAndUnsafePermissions(t *testing.T) {
	root := linuxSecureRoot(t)
	dir := filepath.Join(root, "state")
	if err := os.Mkdir(dir, 0750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, filepath.Join(dir, "state-copy.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := readStateFile(path); err == nil {
		t.Fatal("hard-linked state accepted")
	}
	lock := filepath.Join(dir, "lock")
	if err := os.Link(path, lock); err != nil {
		t.Fatal(err)
	}
	if _, err := openOwnedLock(lock); err == nil {
		t.Fatal("hard-linked lock accepted")
	}
	if err := os.Chmod(filepath.Join(dir, "state-copy.json"), 0660); err != nil {
		t.Fatal(err)
	}
	if _, err := readStateFile(filepath.Join(dir, "state-copy.json")); err == nil {
		t.Fatal("unsafe permissions accepted")
	}
}

func TestLinuxAuditDescriptorCannotFollowReplacement(t *testing.T) {
	root := linuxSecureRoot(t)
	dir := filepath.Join(root, "audit")
	if err := os.Mkdir(dir, 0750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "events.jsonl")
	f, err := openAuditFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := validateAuditFile(f); err == nil {
		t.Fatal("unlinked audit descriptor accepted")
	}
	_ = f.Close()
}

func TestLinuxAtomicStateWriteUsesPrivateStagingAndSyncs(t *testing.T) {
	root := linuxSecureRoot(t)
	dir := filepath.Join(root, "state")
	if err := os.Mkdir(dir, 0750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.json")
	if err := writeStateFile(path, []byte(`[{}]`)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != `[{}]` {
		t.Fatalf("state write mismatch: %q %v", b, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".docker-state-") {
			t.Fatalf("staging file remains: %s", entry.Name())
		}
	}
}
