package dbhelper

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Record struct {
	Key, SchoolSlug, PlanHash, Nonce, State, DatabaseName, Username, Marker, CredentialRef string
	DatabaseCreated, UserCreated, GrantsComplete                                           bool
	CreatedAt, UpdatedAt                                                                   time.Time
}
type store struct{ path string }

func (s *store) with(fn func(*[]Record) error) error {
	if err := secureParent(s.path); err != nil {
		return err
	}
	for _, p := range []string{s.path, s.path + ".lock"} {
		if i, e := os.Lstat(p); e == nil {
			if i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0 {
				return fmt.Errorf("state file is unsafe")
			}
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	f, e := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	var rows []Record
	if b, e := os.ReadFile(s.path); e == nil {
		if e = json.Unmarshal(b, &rows); e != nil {
			return fmt.Errorf("state is corrupt: %w", e)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if e = fn(&rows); e != nil {
		return e
	}
	b, e := json.MarshalIndent(rows, "", "  ")
	if e != nil {
		return e
	}
	t, e := os.CreateTemp(filepath.Dir(s.path), ".db-state-")
	if e != nil {
		return e
	}
	n := t.Name()
	defer os.Remove(n)
	_ = t.Chmod(0600)
	if _, e = t.Write(b); e == nil {
		e = t.Sync()
	}
	if ce := t.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(n, s.path); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(s.path))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func (s *store) lockSchool(slug string) (func(), error) {
	if !validSlug(slug) {
		return nil, fmt.Errorf("invalid school")
	}
	d := filepath.Join(filepath.Dir(s.path), ".locks")
	if e := os.MkdirAll(d, 0750); e != nil {
		return nil, e
	}
	if i, e := os.Lstat(d); e != nil || i.Mode()&os.ModeSymlink != 0 || !i.IsDir() || i.Mode().Perm()&0022 != 0 {
		return nil, fmt.Errorf("lock directory is unsafe")
	}
	lockPath := filepath.Join(d, slug+".lock")
	if i, e := os.Lstat(lockPath); e == nil && (i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0) {
		return nil, fmt.Errorf("school lock is unsafe")
	}
	f, e := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		f.Close()
		return nil, e
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
func (s *store) begin(r Request) (bool, error) {
	replay := false
	e := s.with(func(rows *[]Record) error {
		key := r.SchoolSlug + ":" + r.AuthorizedOperation + ":" + r.IdempotencyKey
		for _, x := range *rows {
			if x.Key == key {
				if x.PlanHash != r.PlanHash {
					return fmt.Errorf("conflicting idempotency key")
				}
				replay = true
				return nil
			}
			if x.Nonce == r.Nonce {
				return fmt.Errorf("nonce replay")
			}
		}
		now := time.Now().UTC()
		*rows = append(*rows, Record{Key: key, SchoolSlug: r.SchoolSlug, PlanHash: r.PlanHash, Nonce: r.Nonce, State: "received", CreatedAt: now, UpdatedAt: now})
		return nil
	})
	return replay, e
}
func (s *store) find(r Request) (*Record, error) {
	var found *Record
	err := s.with(func(rows *[]Record) error {
		key := r.SchoolSlug + ":" + r.AuthorizedOperation + ":" + r.IdempotencyKey
		for _, x := range *rows {
			if x.Key == key {
				y := x
				found = &y
				break
			}
		}
		return nil
	})
	return found, err
}
func (s *store) update(nonce, state string, mutate func(*Record)) error {
	return s.with(func(rows *[]Record) error {
		for i := range *rows {
			if (*rows)[i].Nonce == nonce {
				(*rows)[i].State = state
				(*rows)[i].UpdatedAt = time.Now().UTC()
				if mutate != nil {
					mutate(&(*rows)[i])
				}
				return nil
			}
		}
		return fmt.Errorf("record missing")
	})
}
func (s *store) recover() error {
	return s.with(func(rows *[]Record) error {
		for i := range *rows {
			if (*rows)[i].State == "received" || (*rows)[i].State == "database_created" || (*rows)[i].State == "user_created" || (*rows)[i].State == "grants_incomplete" {
				(*rows)[i].State = "recovered"
				(*rows)[i].UpdatedAt = time.Now().UTC()
			}
		}
		return nil
	})
}
