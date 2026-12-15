package infra

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/techknights/educraft360-central/provisioner/internal/security"
)

// NginxProxy manages only files in the dedicated school include directory. It
// never writes the shared default.conf or the loader include file.
type NginxProxy struct {
	SchoolConfigDir, ValidateCommand, ReloadCommand string
	Runner                                          CommandRunner
	mu                                              sync.Mutex
}

// BuildSchoolNginxConfig emits the only supported school virtual-host shape.
// Domain, certificate paths and upstream are all validated before interpolation;
// callers cannot inject directives or arbitrary upstream destinations.
func BuildSchoolNginxConfig(domain, certFile, keyFile, upstream string) ([]byte, error) {
	u, err := url.Parse(domain)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.ContainsAny(domain, "\r\n{};") {
		return nil, errors.New("invalid HTTPS school domain")
	}
	if !filepath.IsAbs(certFile) || !filepath.IsAbs(keyFile) || strings.Contains(certFile, "..") || strings.Contains(keyFile, "..") || strings.ContainsAny(certFile+keyFile, "\r\n;{}") {
		return nil, errors.New("invalid certificate paths")
	}
	if !strings.HasPrefix(upstream, "educraft-school-") || strings.ContainsAny(upstream, "\r\n/\\;{}") {
		return nil, errors.New("invalid school upstream")
	}
	return []byte(fmt.Sprintf("server {\n    listen 443 ssl;\n    server_name %s;\n    ssl_certificate %s;\n    ssl_certificate_key %s;\n    client_max_body_size 32m;\n    proxy_read_timeout 60s;\n    location / {\n        proxy_set_header Host $host;\n        proxy_set_header X-Real-IP $remote_addr;\n        proxy_set_header X-Forwarded-Proto https;\n        proxy_pass http://%s;\n    }\n}\n", u.Hostname(), certFile, keyFile, upstream)), nil
}

func (n *NginxProxy) Validate(ctx context.Context, config []byte) error {
	if n == nil || n.SchoolConfigDir == "" {
		return errors.New("nginx school config directory is not configured")
	}
	if !filepath.IsAbs(n.SchoolConfigDir) {
		return errors.New("nginx school config directory must be absolute")
	}
	if len(config) == 0 {
		return errors.New("empty nginx config")
	}
	return nil
}
func (n *NginxProxy) target(slug string) (string, error) {
	if err := security.Slug(slug); err != nil {
		return "", err
	}
	if filepath.IsAbs(slug) || strings.ContainsAny(slug, `/\\`) || strings.Contains(slug, "..") {
		return "", errors.New("invalid nginx school identifier")
	}
	root, err := filepath.Abs(n.SchoolConfigDir)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("nginx school config directory is unavailable or unsafe")
	}
	path := filepath.Join(root, slug+".conf")
	rel, err := filepath.Rel(root, path)
	if err != nil || rel != slug+".conf" {
		return "", errors.New("nginx target escapes school config directory")
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("nginx target is a symlink")
	}
	return path, nil
}
func (n *NginxProxy) Activate(ctx context.Context, slug string, config []byte) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.Validate(ctx, config); err != nil {
		return err
	}
	target, err := n.target(slug)
	if err != nil {
		return err
	}
	lockFile, err := os.OpenFile(filepath.Join(n.SchoolConfigDir, ".provisioner.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lockFile.Close()
	if err = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
	previous, previousErr := os.ReadFile(target)
	hadPrevious := previousErr == nil
	if previousErr != nil && !os.IsNotExist(previousErr) {
		return previousErr
	}
	if hadPrevious {
		if err = os.WriteFile(target+".previous", previous, 0640); err != nil {
			return err
		}
	}
	staged, err := os.CreateTemp(n.SchoolConfigDir, ".school-nginx-")
	if err != nil {
		return err
	}
	stagedName := staged.Name()
	defer os.Remove(stagedName)
	if err = staged.Chmod(0640); err == nil {
		_, err = staged.Write(config)
	}
	if closeErr := staged.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(stagedName, target); err != nil {
		return err
	}
	if err = n.validateAndReload(ctx); err != nil {
		rollbackErr := n.restore(target, previous, hadPrevious)
		if rollbackErr == nil {
			rollbackErr = n.validateAndReload(ctx)
		}
		if rollbackErr != nil {
			return fmt.Errorf("nginx activation failed: %w; rollback failed: %v", err, rollbackErr)
		}
		return fmt.Errorf("nginx activation failed: %w", err)
	}
	return nil
}
func (n *NginxProxy) validateAndReload(ctx context.Context) error {
	if n.ValidateCommand == "" || n.ReloadCommand == "" {
		return errors.New("nginx validation and reload commands are both required")
	}
	if n.Runner == nil {
		return errors.New("nginx command runner is not configured")
	}
	if n.ValidateCommand != "" {
		if out, err := n.Runner.Run(ctx, n.ValidateCommand, "-t"); err != nil {
			return fmt.Errorf("nginx syntax validation failed: %w: %s", err, string(out))
		}
	}
	if n.ReloadCommand != "" {
		if out, err := n.Runner.Run(ctx, n.ReloadCommand, "-s", "reload"); err != nil {
			return fmt.Errorf("nginx reload failed: %w: %s", err, string(out))
		}
	}
	return nil
}
func (n *NginxProxy) restore(target string, previous []byte, hadPrevious bool) error {
	if hadPrevious {
		return os.WriteFile(target, previous, 0640)
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
func (n *NginxProxy) Rollback(ctx context.Context, slug string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	target, err := n.target(slug)
	if err != nil {
		return err
	}
	lockFile, err := os.OpenFile(filepath.Join(n.SchoolConfigDir, ".provisioner.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lockFile.Close()
	if err = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
	backup, err := os.ReadFile(target + ".previous")
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if os.IsNotExist(err) {
		// First activation has no previous config; removing it restores the original state.
		if err = os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if err = os.WriteFile(target, backup, 0640); err != nil {
		return err
	}
	return n.validateAndReload(ctx)
}
