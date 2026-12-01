package infra

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}
type OSCommandRunner struct{}

func (OSCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

type ComposeDocker struct {
	Runner  CommandRunner
	WorkDir string
}

func (d ComposeDocker) ReconcileCompose(ctx context.Context, project string, compose []byte) error {
	if d.Runner == nil {
		return fmt.Errorf("docker runner is not configured")
	}
	if strings.Contains(project, "/") || strings.Contains(project, "..") || project == "" {
		return fmt.Errorf("invalid compose project")
	}
	if d.WorkDir == "" {
		return fmt.Errorf("docker work directory is not configured")
	}
	if err := os.MkdirAll(d.WorkDir, 0750); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Clean(d.WorkDir), "compose-")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if _, err = file.Write(compose); err == nil {
		err = file.Chmod(0640)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if out, err := d.Runner.Run(ctx, "docker", "compose", "-p", project, "-f", name, "config"); err != nil {
		return fmt.Errorf("compose validation failed: %w: %s", err, string(out))
	}
	if out, err := d.Runner.Run(ctx, "docker", "compose", "-p", project, "-f", name, "up", "-d", "--remove-orphans"); err != nil {
		return fmt.Errorf("compose startup failed: %w: %s", err, string(out))
	}
	return nil
}
func (d ComposeDocker) Healthy(ctx context.Context, project string) error {
	if d.Runner == nil {
		return fmt.Errorf("docker runner is not configured")
	}
	out, err := d.Runner.Run(ctx, "docker", "compose", "-p", project, "ps", "--format", "json")
	if err != nil {
		return fmt.Errorf("docker health inspection failed: %w: %s", err, string(out))
	}
	return nil
}
