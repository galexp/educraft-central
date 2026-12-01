package infra

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type NginxProxy struct {
	ConfigPath      string
	ValidateCommand string
	ReloadCommand   string
	Runner          CommandRunner
	mu              sync.Mutex
}

func (n *NginxProxy) Validate(ctx context.Context, config []byte) error {
	if n == nil || n.ConfigPath == "" {
		return fmt.Errorf("nginx config path is not configured")
	}
	if len(config) == 0 {
		return fmt.Errorf("empty nginx config")
	}
	return nil
}
func (n *NginxProxy) Activate(ctx context.Context, name string, config []byte) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.Validate(ctx, config); err != nil {
		return err
	}
	dir := filepath.Dir(n.ConfigPath)
	tmp, err := os.CreateTemp(dir, ".nginx-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(config); err == nil {
		err = tmp.Chmod(0640)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	backup := n.ConfigPath + ".previous"
	if old, err := os.ReadFile(n.ConfigPath); err == nil {
		if err = os.WriteFile(backup, old, 0640); err != nil {
			return err
		}
	}
	if err = os.Rename(tmpName, n.ConfigPath); err != nil {
		return err
	}
	if n.Runner != nil && n.ValidateCommand != "" {
		if out, err := n.Runner.Run(ctx, n.ValidateCommand, "-t"); err != nil {
			_ = n.restoreBackup()
			return fmt.Errorf("nginx validation failed: %w: %s", err, string(out))
		}
	}
	if n.Runner != nil && n.ReloadCommand != "" {
		if out, err := n.Runner.Run(ctx, n.ReloadCommand, "-s", "reload"); err != nil {
			_ = n.restoreBackup()
			return fmt.Errorf("nginx reload failed: %w: %s", err, string(out))
		}
	}
	return nil
}
func (n *NginxProxy) restoreBackup() error {
	data, err := os.ReadFile(n.ConfigPath + ".previous")
	if err != nil {
		return err
	}
	return os.WriteFile(n.ConfigPath, data, 0640)
}
func (n *NginxProxy) Rollback(ctx context.Context, name string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	backup := n.ConfigPath + ".previous"
	data, err := os.ReadFile(backup)
	if err != nil {
		return err
	}
	return os.WriteFile(n.ConfigPath, data, 0640)
}
