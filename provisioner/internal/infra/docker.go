package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}
type OSCommandRunner struct{}

func (OSCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// ComposeDocker accepts only bytes produced by the trusted Compose template.
// It does not treat docker compose config as a security boundary.
type ComposeDocker struct {
	Runner                 CommandRunner
	AllowedNetworks        []string
	AllowedImages          []string
	ApprovedRoutingNetwork string
}

func (d ComposeDocker) ValidateSpec(s DeploymentSpec) error {
	if err := ValidateDeploymentSpec(s); err != nil {
		return err
	}
	if len(d.AllowedImages) != 2 || len(d.AllowedNetworks) != 2 || d.ApprovedRoutingNetwork == "" {
		return fmt.Errorf("approved image and network allowlists are required")
	}
	if d.ApprovedRoutingNetwork == "educraft-docker_app-network" || s.RoutingNetwork != d.ApprovedRoutingNetwork {
		return fmt.Errorf("routing network is not the configured approved network")
	}
	if !sameSet(d.AllowedImages, []string{s.AppImage, s.WebImage}) || !sameSet(d.AllowedNetworks, []string{s.PrivateNetwork, s.RoutingNetwork}) {
		return fmt.Errorf("image or network allowlist is incomplete or contains unexpected entries")
	}
	if err := validateExecutionPaths(s); err != nil {
		return err
	}
	return nil
}

func sameSet(actual, expected []string) bool {
	seen := make(map[string]struct{}, len(actual))
	for _, value := range actual {
		if _, ok := seen[value]; ok {
			return false
		}
		seen[value] = struct{}{}
	}
	for _, value := range expected {
		if _, ok := seen[value]; !ok {
			return false
		}
	}
	return len(seen) == len(expected)
}

func validateExecutionPaths(s DeploymentSpec) error {
	root, err := canonicalExistingPath(s.DeploymentRoot)
	if err != nil {
		return fmt.Errorf("deployment root is unavailable: %w", err)
	}
	if err := requireOwned(root); err != nil {
		return err
	}
	for _, target := range []string{s.DeploymentDir, filepath.Dir(s.ComposePath), s.StoragePath, s.BootstrapPath} {
		canonical, err := canonicalExistingPath(target)
		if err != nil {
			return fmt.Errorf("unsafe deployment path: %w", err)
		}
		if !within(root, canonical) {
			return fmt.Errorf("deployment path escapes trusted root")
		}
		if err := requireOwned(canonical); err != nil {
			return err
		}
	}
	return nil
}

func canonicalExistingPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path must be absolute")
	}
	clean := filepath.Clean(path)
	cur := clean
	for {
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("symlink path component: %s", cur)
			}
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			return filepath.Abs(resolved)
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("no existing parent")
		}
		cur = parent
	}
}

func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func requireOwned(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("deployment path is not owned by the provisioner: %s", path)
	}
	return nil
}
func (d ComposeDocker) ReconcileCompose(ctx context.Context, s DeploymentSpec, compose []byte) error {
	if d.Runner == nil {
		return fmt.Errorf("docker runner is not configured")
	}
	if err := d.ValidateSpec(s); err != nil {
		return err
	}
	expected, err := RenderCompose(s)
	if err != nil {
		return err
	}
	if !bytes.Equal(bytes.TrimSpace(compose), bytes.TrimSpace(expected)) {
		return fmt.Errorf("compose does not exactly match the approved generated specification")
	}
	projectDir, composePath := s.DeploymentDir, s.ComposePath
	if err := safeComposePath(projectDir, composePath); err != nil {
		return err
	}
	info, err := os.Lstat(composePath)
	if err != nil {
		return fmt.Errorf("compose file unavailable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("compose file cannot be a symlink")
	}
	actual, err := os.ReadFile(composePath)
	if err != nil {
		return fmt.Errorf("compose file cannot be read: %w", err)
	}
	if !bytes.Equal(bytes.TrimSpace(actual), bytes.TrimSpace(compose)) {
		return fmt.Errorf("compose file changed after validation")
	}
	args := []string{"compose", "--project-directory", projectDir, "-p", s.ProjectName, "-f", composePath, "config"}
	if out, err := d.Runner.Run(ctx, "docker", args...); err != nil {
		return fmt.Errorf("compose validation failed: %w: %s", err, string(out))
	}
	args = []string{"compose", "--project-directory", projectDir, "-p", s.ProjectName, "-f", composePath, "up", "-d"}
	if out, err := d.Runner.Run(ctx, "docker", args...); err != nil {
		return fmt.Errorf("compose startup failed: %w: %s", err, string(out))
	}
	return nil
}
func safeComposePath(dir, path string) error {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(path) {
		return fmt.Errorf("compose project paths must be absolute")
	}
	root, _ := filepath.Abs(dir)
	if info, err := os.Lstat(root); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("compose project directory cannot be a symlink")
	}
	file, _ := filepath.Abs(path)
	rel, err := filepath.Rel(root, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("compose file escapes project directory")
	}
	if filepath.Ext(file) != ".yml" && filepath.Ext(file) != ".yaml" {
		return fmt.Errorf("unexpected compose file extension")
	}
	return nil
}
func (d ComposeDocker) Healthy(ctx context.Context, s DeploymentSpec) error {
	if err := d.ValidateSpec(s); err != nil {
		return err
	}
	out, err := d.Runner.Run(ctx, "docker", "compose", "--project-directory", s.DeploymentDir, "-p", s.ProjectName, "-f", s.ComposePath, "ps", "--format", "json")
	if err != nil {
		return fmt.Errorf("docker health inspection failed: %w: %s", err, string(out))
	}
	return VerifyHealthyContainers(out, "app", "web")
}

type ContainerHealth struct {
	Service string `json:"Service"`
	Name    string `json:"Name"`
	State   string `json:"State"`
	Health  string `json:"Health"`
}

func VerifyHealthyContainers(data []byte, required ...string) error {
	var rows []ContainerHealth
	if err := json.Unmarshal(data, &rows); err != nil {
		return fmt.Errorf("invalid container health response: %w", err)
	}
	if len(rows) != len(required) {
		return fmt.Errorf("expected exactly %d managed containers, got %d", len(required), len(rows))
	}
	seen := make(map[string]bool, len(required))
	for _, row := range rows {
		matched := ""
		for _, service := range required {
			if row.Service == service || row.Name == service {
				if matched != "" {
					return fmt.Errorf("container identity is ambiguous")
				}
				matched = service
			}
		}
		if matched == "" || seen[matched] {
			return fmt.Errorf("unexpected or duplicate container service")
		}
		seen[matched] = true
		if row.State != "running" || row.Health != "healthy" {
			return fmt.Errorf("container %s is not running and healthy", matched)
		}
	}
	for _, service := range required {
		if !seen[service] {
			return fmt.Errorf("required container %s is missing", service)
		}
	}
	return nil
}
