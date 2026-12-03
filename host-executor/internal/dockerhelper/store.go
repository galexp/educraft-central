package dockerhelper

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type operationRecord struct {
	Key, School, Operation, PlanHash, Nonce, State, StableID string
	CreatedAt, UpdatedAt                                     time.Time
}
type operationStore struct{ path string }

func (s *operationStore) prepare() error {
	d := filepath.Dir(s.path)
	if err := secureParent(s.path); err != nil {
		return err
	}
	i, err := os.Lstat(d)
	if err != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("state directory is unsafe")
	}
	if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("state directory ownership is unsafe")
	}
	for _, p := range []string{s.path, s.path + ".lock"} {
		if x, e := os.Lstat(p); e == nil {
			if x.Mode()&os.ModeSymlink != 0 || !x.Mode().IsRegular() || x.Mode().Perm()&0077 != 0 {
				return fmt.Errorf("state file is unsafe")
			}
			if st, ok := x.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
				return fmt.Errorf("state file ownership is unsafe")
			}
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	return nil
}

func (s *operationStore) with(fn func(*[]operationRecord) error) error {
	if err := s.prepare(); err != nil {
		return err
	}
	f, err := openOwnedLock(s.path + ".lock")
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	var rows []operationRecord
	if b, e := readStateFile(s.path); e == nil {
		if err = json.Unmarshal(b, &rows); err != nil {
			return fmt.Errorf("state is corrupt: %w", err)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if err = fn(&rows); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	return writeStateFile(s.path, b)
}

func (s *operationStore) recover() error {
	return s.with(func(rows *[]operationRecord) error {
		for i := range *rows {
			if (*rows)[i].State == "received" || (*rows)[i].State == "validating" {
				(*rows)[i].State = "recovered"
				(*rows)[i].UpdatedAt = time.Now().UTC()
			}
		}
		return nil
	})
}
func (s *operationStore) lockSchool(school string) (func(), error) {
	if !safeMeta(school) {
		return nil, fmt.Errorf("invalid school identity")
	}
	d := filepath.Join(filepath.Dir(s.path), ".locks")
	if err := ensureLockDir(d); err != nil {
		return nil, err
	}
	f, err := openOwnedLock(filepath.Join(d, school+".lock"))
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}

// begin records acceptance before validation is reported. A matching
// idempotency key returns the existing record; a nonce used with another key
// is always rejected.
func (s *operationStore) begin(e DockerOperationEnvelope, result DockerValidationResult) (operationRecord, bool, error) {
	var existing operationRecord
	replay := false
	err := s.with(func(rows *[]operationRecord) error {
		key := e.Plan.SchoolSlug + ":" + e.AuthorizedOperation + ":" + e.IdempotencyKey
		for _, row := range *rows {
			if row.Key == key {
				if row.PlanHash != e.PlanHash {
					return fmt.Errorf("conflicting idempotency key")
				}
				existing, replay = row, true
				return nil
			}
			if row.Nonce == e.Nonce {
				return fmt.Errorf("nonce replay")
			}
		}
		now := time.Now().UTC()
		existing = operationRecord{Key: key, School: e.Plan.SchoolSlug, Operation: e.AuthorizedOperation, PlanHash: e.PlanHash, Nonce: e.Nonce, State: "validated", StableID: result.StableID, CreatedAt: now, UpdatedAt: now}
		*rows = append(*rows, existing)
		return nil
	})
	return existing, replay, err
}

func (s *operationStore) update(key, state string) error {
	return s.with(func(rows *[]operationRecord) error {
		for i := range *rows {
			if (*rows)[i].Key == key {
				(*rows)[i].State = state
				(*rows)[i].UpdatedAt = time.Now().UTC()
				return nil
			}
		}
		return fmt.Errorf("operation record not found")
	})
}
