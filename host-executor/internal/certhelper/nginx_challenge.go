package certhelper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// NginxChallengeAdapter manages only temporary HTTP-01 virtual hosts in the
// dedicated school include directory. It never modifies default.conf.
// The caller must hold the global issuance/renewal lock for the full lifecycle.
type NginxChallengeAdapter struct {
	SchoolConfigDir string
	Container       string
	AllowedDomains  map[string]bool
}

func (a NginxChallengeAdapter) nginx(ctx context.Context, args ...string) error {
	container := a.Container
	if container == "" {
		container = "educraft_nginx"
	}
	if container != "educraft_nginx" {
		return errors.New("unapproved nginx container")
	}
	cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", container, "nginx"}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("nginx operation failed: %w: %s", err, string(output))
	}
	return nil
}

func (a NginxChallengeAdapter) ActivateChallenge(ctx context.Context, domain, configuration string) (func(context.Context) error, error) {
	expected, err := ChallengeServerConfig(domain, a.AllowedDomains)
	if err != nil {
		return nil, err
	}
	if configuration != expected {
		return nil, errors.New("challenge configuration differs from authorised template")
	}
	root := a.SchoolConfigDir
	if !filepath.IsAbs(root) || filepath.Clean(root) == "/" {
		return nil, errors.New("invalid school config root")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe school config root")
	}
	filename, err := ChallengeConfigFilename(domain, a.AllowedDomains)
	if err != nil {
		return nil, err
	}
	target := filepath.Join(root, filename)
	if _, err := os.Lstat(target); err == nil {
		return nil, errors.New("challenge file already exists")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	// File-level lock prevents concurrent Nginx config edits by other instances
	// of this adapter. Global certificate locking is required separately.
	lock, err := os.OpenFile(filepath.Join(root, ".ssl-challenge.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	staged, err := os.CreateTemp(root, ".ssl-challenge-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(staged.Name())
	if err = staged.Chmod(0640); err == nil {
		_, err = staged.WriteString(configuration)
	}
	if closeErr := staged.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	// Publish atomically without replacing an existing challenge, including
	// one created after the initial existence check.
	if err := os.Link(staged.Name(), target); err != nil {
		return nil, err
	}
	restore := func(cleanCtx context.Context) error {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := a.nginx(cleanCtx, "-t"); err != nil {
			return err
		}
		return a.nginx(cleanCtx, "-s", "reload")
	}
	if err := a.nginx(ctx, "-t"); err != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return nil, errors.Join(err, restore(cleanCtx))
	}
	if err := a.nginx(ctx, "-s", "reload"); err != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return nil, errors.Join(err, restore(cleanCtx))
	}
	return restore, nil
}

// ValidateNginxConfigPath rejects any path not owned by the dedicated include
// directory, including traversal and non-school filenames.
func ValidateNginxConfigPath(root, path string) error {
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return errors.New("absolute paths required")
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.Dir(rel) != "." {
		return errors.New("nginx config outside school include directory")
	}
	return nil
}
