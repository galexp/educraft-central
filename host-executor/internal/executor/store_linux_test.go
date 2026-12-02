//go:build linux

package executor

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLinuxStateFlockAcrossProcesses(t *testing.T) {
	if os.Getenv("EXECUTOR_FLOCK_HELPER") == "1" {
		s := newStore(os.Getenv("EXECUTOR_STATE_PATH"), "")
		_ = s.withLock(func(_ *[]OperationRecord) error {
			_ = os.WriteFile(os.Getenv("EXECUTOR_READY"), []byte("ready"), 0600)
			time.Sleep(300 * time.Millisecond)
			return nil
		})
		return
	}
	root := t.TempDir()
	path := filepath.Join(root, "state.json")
	ready := filepath.Join(root, "ready")
	cmd := exec.Command(os.Args[0], "-test.run=TestLinuxStateFlockAcrossProcesses")
	cmd.Env = append(os.Environ(), "EXECUTOR_FLOCK_HELPER=1", "EXECUTOR_STATE_PATH="+path, "EXECUTOR_READY="+ready)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := os.Stat(ready); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("lock helper not ready")
	}
	start := time.Now()
	s := newStore(path, "")
	if err := s.withLock(func(_ *[]OperationRecord) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 200*time.Millisecond {
		t.Fatal("flock did not serialize independent process")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
