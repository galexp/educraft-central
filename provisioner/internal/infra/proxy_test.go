package infra

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type proxyRunner struct {
	mu         sync.Mutex
	calls      int
	failReload bool
}

func (r *proxyRunner) Run(_ context.Context, command string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.failReload && command == "reload" {
		return []byte("reload failed"), os.ErrInvalid
	}
	return nil, nil
}
func proxyForTest(dir string, runner *proxyRunner) *NginxProxy {
	return &NginxProxy{SchoolConfigDir: dir, ValidateCommand: "validate", ReloadCommand: "reload", Runner: runner}
}
func TestNginxPerSchoolActivation(t *testing.T) {
	dir := t.TempDir()
	runner := &proxyRunner{}
	n := proxyForTest(dir, runner)
	if err := n.Activate(context.Background(), "school-alpha", []byte("server {}")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "school-alpha.conf")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "default.conf")); !os.IsNotExist(err) {
		t.Fatal("shared default config was touched")
	}
}
func TestNginxRejectsUnsafeTarget(t *testing.T) {
	n := proxyForTest(t.TempDir(), &proxyRunner{})
	for _, slug := range []string{"../bad", "/absolute", "bad/name", "bad.conf"} {
		if err := n.Activate(context.Background(), slug, []byte("server {}")); err == nil {
			t.Fatalf("accepted unsafe slug %q", slug)
		}
	}
}
func TestNginxRollbackAfterReloadFailure(t *testing.T) {
	dir := t.TempDir()
	runner := &proxyRunner{}
	n := proxyForTest(dir, runner)
	if err := n.Activate(context.Background(), "school", []byte("old")); err != nil {
		t.Fatal(err)
	}
	runner.failReload = true
	if err := n.Activate(context.Background(), "school", []byte("new")); err == nil {
		t.Fatal("reload failure was accepted")
	}
	data, err := os.ReadFile(filepath.Join(dir, "school.conf"))
	if err != nil || string(data) != "old" {
		t.Fatalf("previous config not restored: %q %v", data, err)
	}
}
func TestNginxConcurrentSchools(t *testing.T) {
	dir := t.TempDir()
	n := proxyForTest(dir, &proxyRunner{})
	var wg sync.WaitGroup
	for _, slug := range []string{"one", "two", "three"} {
		wg.Add(1)
		go func(s string) {
			defer wg.Done()
			if err := n.Activate(context.Background(), s, []byte(s)); err != nil {
				t.Error(err)
			}
		}(slug)
	}
	wg.Wait()
	for _, slug := range []string{"one", "two", "three"} {
		if _, err := os.Stat(filepath.Join(dir, slug+".conf")); err != nil {
			t.Fatal(err)
		}
	}
}
