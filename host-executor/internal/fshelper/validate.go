package fshelper

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func ValidateConfig(c Config) error {
	if c.Root == "" || !filepath.IsAbs(c.Root) || c.SocketPath == "" || !filepath.IsAbs(c.SocketPath) {
		return fmt.Errorf("absolute root and socket are required")
	}
	if c.AuditPath == "" || !filepath.IsAbs(c.AuditPath) {
		return fmt.Errorf("audit path is required")
	}
	if c.StatePath == "" || !filepath.IsAbs(c.StatePath) {
		return fmt.Errorf("state path is required")
	}
	if len(c.AllowedUIDs) == 0 && len(c.AllowedGIDs) == 0 {
		return fmt.Errorf("peer policy is required")
	}
	if c.PeerPolicy != "all" && c.PeerPolicy != "any" {
		return fmt.Errorf("peer policy must be all or any")
	}
	if c.SigningKey == "" {
		return fmt.Errorf("signing key is required")
	}
	if c.ServiceUser == "" || c.ServiceUser == "root" {
		return fmt.Errorf("dedicated non-root service user is required")
	}
	if c.MaxConcurrent <= 0 || c.MaxPerMinute <= 0 {
		return fmt.Errorf("limits are required")
	}
	return nil
}
func ownedDir(path string) error {
	if err := noSymlinkAncestors(path); err != nil {
		return err
	}
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("root is unsafe")
	}
	if info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("root permissions are unsafe")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("root ownership is unsafe")
	}
	return nil
}

func noSymlinkAncestors(path string) error {
	p := filepath.Clean(path)
	for {
		i, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if i.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path ancestor is a symlink")
		}
		n := filepath.Dir(p)
		if n == p {
			break
		}
		p = n
	}
	return nil
}

func secureParent(path string) error {
	d := filepath.Dir(path)
	if err := noSymlinkAncestors(d); err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0750); err != nil {
		return err
	}
	i, err := os.Lstat(d)
	if err != nil || i.Mode()&os.ModeSymlink != 0 || !i.IsDir() {
		return fmt.Errorf("parent directory is unsafe")
	}
	if i.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("parent directory permissions are unsafe")
	}
	if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("parent directory ownership is unsafe")
	}
	return nil
}
