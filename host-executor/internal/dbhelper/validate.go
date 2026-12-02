package dbhelper

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func ValidateConfig(c Config) error {
	if c.SocketPath == "" || !filepath.IsAbs(c.SocketPath) || c.AuditPath == "" || !filepath.IsAbs(c.AuditPath) || c.StatePath == "" || !filepath.IsAbs(c.StatePath) {
		return fmt.Errorf("absolute socket, audit and state paths are required")
	}
	if c.SigningKey == "" || c.ServiceUser == "" || c.ServiceUser == "root" {
		return fmt.Errorf("signing key and dedicated non-root service user are required")
	}
	if len(c.AllowedUIDs) == 0 && len(c.AllowedGIDs) == 0 {
		return fmt.Errorf("peer policy is required")
	}
	if c.PeerPolicy != "all" && c.PeerPolicy != "any" {
		return fmt.Errorf("peer policy must be all or any")
	}
	if c.MaxConcurrent <= 0 || c.MaxPerMinute <= 0 {
		return fmt.Errorf("limits are required")
	}
	if c.ApplyEnabled && c.DSN == "" {
		return fmt.Errorf("DSN is required when apply mode is enabled")
	}
	return nil
}
func secureParent(path string) error {
	d := filepath.Dir(path)
	if err := os.MkdirAll(d, 0750); err != nil {
		return err
	}
	i, e := os.Lstat(d)
	if e != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("parent directory is unsafe")
	}
	if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("parent ownership is unsafe")
	}
	return nil
}
