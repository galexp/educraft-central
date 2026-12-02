package fshelper

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Record struct {
	Key, School, Operation, PlanHash, Nonce, State string
	CreatedAt, UpdatedAt                           time.Time
}
type store struct{ path string }

func (s *store) securePaths() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("state directory is unsafe")
	}
	if info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("state directory permissions are unsafe")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("state directory ownership is unsafe")
	}
	for _, p := range []string{s.path, s.path + ".lock"} {
		if i, e := os.Lstat(p); e == nil {
			if i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0 {
				return fmt.Errorf("state file is unsafe")
			}
			if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
				return fmt.Errorf("state file ownership is unsafe")
			}
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	return nil
}

func (s *store) with(fn func(*[]Record) error) error {
	if err := s.securePaths(); err != nil {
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
	tmp, e := os.CreateTemp(filepath.Dir(s.path), ".fs-state-")
	if e != nil {
		return e
	}
	n := tmp.Name()
	defer os.Remove(n)
	_ = tmp.Chmod(0600)
	if _, e = tmp.Write(b); e == nil {
		e = tmp.Sync()
	}
	if ce := tmp.Close(); e == nil {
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

func (s *store) lockSchool(project string) (func(), error) {
	if !safe(project) {
		return nil, fmt.Errorf("invalid school")
	}
	dir := filepath.Join(filepath.Dir(s.path), ".locks")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, project+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
func (s *store) begin(r Request) (bool, error) {
	var replay bool
	err := s.with(func(rows *[]Record) error {
		idem := r.ProjectName + ":" + r.AuthorizedOperation + ":" + r.IdempotencyKey
		for _, x := range *rows {
			if x.Nonce == r.Nonce {
				return fmt.Errorf("nonce replay")
			}
			if x.Key == idem {
				if x.PlanHash != r.PlanHash {
					return fmt.Errorf("conflicting idempotency key")
				}
				replay = true
				return nil
			}
		}
		now := time.Now().UTC()
		*rows = append(*rows, Record{Key: idem, School: r.ProjectName, Operation: r.AuthorizedOperation, PlanHash: r.PlanHash, Nonce: r.Nonce, State: "received", CreatedAt: now, UpdatedAt: now})
		return nil
	})
	return replay, err
}
func (s *store) update(nonce, state string) error {
	return s.with(func(rows *[]Record) error {
		for i := range *rows {
			if (*rows)[i].Nonce == nonce {
				(*rows)[i].State = state
				(*rows)[i].UpdatedAt = time.Now().UTC()
				return nil
			}
		}
		return fmt.Errorf("record missing")
	})
}
func (s *store) recover() error {
	return s.with(func(rows *[]Record) error {
		for i := range *rows {
			if (*rows)[i].State == "received" {
				(*rows)[i].State = "recovered"
				(*rows)[i].UpdatedAt = time.Now().UTC()
			}
		}
		return nil
	})
}
