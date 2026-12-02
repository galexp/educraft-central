package executor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type OperationState string

const (
	StateReceived  OperationState = "received"
	StateValidated OperationState = "validated"
	StateCompleted OperationState = "completed"
	StateFailed    OperationState = "failed"
	StateRecovered OperationState = "recovered"
)

type OperationRecord struct {
	Key, School, Operation, PlanHash, Nonce, RequestID string
	Plan                                               DeploymentPlan
	State                                              OperationState
	CreatedAt, UpdatedAt                               time.Time
	Error                                              string
}
type operationStore struct{ path string }

func canonicalPlanHash(req DeploymentRequest) (string, error) {
	b, e := json.Marshal(req)
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
func newStore(cpath, auditPath string) *operationStore {
	p := cpath
	if p == "" {
		p = auditPath + ".state.json"
	}
	return &operationStore{path: p}
}
func (s *operationStore) withLock(fn func(*[]OperationRecord) error) error {
	if err := validateStorePath(s.path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0750); err != nil {
		return err
	}
	f, e := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	if info, e := os.Stat(s.path + ".lock"); e != nil || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("state lock permissions are unsafe")
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	var rows []OperationRecord
	if b, e := os.ReadFile(s.path); e == nil {
		if e = json.Unmarshal(b, &rows); e != nil {
			return fmt.Errorf("operation state is corrupt: %w", e)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if e := fn(&rows); e != nil {
		return e
	}
	b, e := json.MarshalIndent(rows, "", "  ")
	if e != nil {
		return e
	}
	tmp, e := os.CreateTemp(filepath.Dir(s.path), ".state-")
	if e != nil {
		return e
	}
	name := tmp.Name()
	defer os.Remove(name)
	if e = tmp.Chmod(0600); e == nil {
		_, e = tmp.Write(b)
	}
	if ce := tmp.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(name, s.path); e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(s.path))
	if e != nil {
		return e
	}
	defer dir.Close()
	if e = dir.Sync(); e != nil {
		return e
	}
	return nil
}

func validateStorePath(path string) error {
	if path == "" || !filepath.IsAbs(path) {
		return fmt.Errorf("state path must be absolute")
	}
	dir := filepath.Dir(path)
	resolved, e := filepath.EvalSymlinks(dir)
	if e != nil {
		return e
	}
	macSystemAlias := (strings.HasPrefix(filepath.Clean(dir), "/var/") && strings.HasPrefix(filepath.Clean(resolved), "/private/var/")) || (strings.HasPrefix(filepath.Clean(dir), "/tmp/") && strings.HasPrefix(filepath.Clean(resolved), "/private/tmp/"))
	if filepath.Clean(resolved) != filepath.Clean(dir) && !macSystemAlias {
		return fmt.Errorf("state directory contains symlink")
	}
	info, e := os.Stat(dir)
	if e != nil {
		return e
	}
	if info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("state directory is writable by group or other")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("state directory is not owned by executor")
	}
	if info, e := os.Lstat(path); e == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("state path is unsafe")
		}
		if info.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("state file permissions are unsafe")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	return nil
}
func (s *operationStore) Begin(req DeploymentRequest, hash string, nonce string) (OperationRecord, error) {
	var out OperationRecord
	e := s.schoolLocked(req.ProjectName, func() error {
		return s.withLock(func(rows *[]OperationRecord) error {
			now := time.Now().UTC()
			for _, r := range *rows {
				if r.Key == req.IdempotencyKey {
					if r.School != req.ProjectName || r.Operation != req.Operation || r.PlanHash != hash {
						return fmt.Errorf("conflicting idempotency key")
					}
					if nonce != "" {
						return fmt.Errorf("operation nonce replayed")
					}
					out = r
					return nil
				}
				if nonce != "" && r.Nonce == nonce {
					return fmt.Errorf("operation nonce replayed")
				}
			}
			out = OperationRecord{Key: req.IdempotencyKey, School: req.ProjectName, Operation: req.Operation, PlanHash: hash, Nonce: nonce, RequestID: req.RequestID, State: StateReceived, CreatedAt: now, UpdatedAt: now}
			*rows = append(*rows, out)
			return nil
		})
	})
	return out, e
}
func (s *operationStore) schoolLocked(school string, fn func() error) error {
	dir := filepath.Join(filepath.Dir(s.path), "locks")
	if e := os.MkdirAll(dir, 0750); e != nil {
		return e
	}
	f, e := os.OpenFile(filepath.Join(dir, school+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}
func (s *operationStore) Update(key string, state OperationState, msg string) error {
	return s.withLock(func(rows *[]OperationRecord) error {
		for i := range *rows {
			if (*rows)[i].Key == key {
				(*rows)[i].State = state
				(*rows)[i].Error = msg
				(*rows)[i].UpdatedAt = time.Now().UTC()
				return nil
			}
		}
		return fmt.Errorf("operation record not found")
	})
}
func (s *operationStore) UpdatePlan(key string, plan DeploymentPlan) error {
	return s.withLock(func(rows *[]OperationRecord) error {
		for i := range *rows {
			if (*rows)[i].Key == key {
				(*rows)[i].Plan = plan
				(*rows)[i].UpdatedAt = time.Now().UTC()
				return nil
			}
		}
		return fmt.Errorf("operation record not found")
	})
}
func (s *operationStore) Recover() error {
	return s.withLock(func(rows *[]OperationRecord) error {
		for i := range *rows {
			if (*rows)[i].State == StateReceived {
				(*rows)[i].State = StateRecovered
				(*rows)[i].Error = "recovered after executor restart"
				(*rows)[i].UpdatedAt = time.Now().UTC()
			}
		}
		return nil
	})
}
