package infra

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/techknights/educraft360-central/provisioner/internal/security"
)

type DeploymentSpec struct {
	ProjectName, ProjectPrefix, AppImage, WebImage, PrivateNetwork, RoutingNetwork, WebAlias, DeploymentRoot, DeploymentDir, ComposePath, StoragePath, BootstrapPath, Domain, AppHealthCheck, WebHealthCheck string
	MemoryMB                                                                                                                                                                                                 int
	CPUs                                                                                                                                                                                                     int
}

const TrustedProjectPrefix = "educraft-school-"

func ValidateDeploymentSpec(s DeploymentSpec) error {
	if s.ProjectPrefix != TrustedProjectPrefix || !strings.HasPrefix(s.ProjectName, TrustedProjectPrefix) || security.Slug(strings.TrimPrefix(s.ProjectName, TrustedProjectPrefix)) != nil {
		return fmt.Errorf("invalid deployment project identity")
	}
	if !imageDigest(s.AppImage) || !imageDigest(s.WebImage) {
		return fmt.Errorf("invalid immutable image reference")
	}
	if s.PrivateNetwork != s.ProjectName+"_private" || s.WebAlias != s.ProjectName+"-web" || s.RoutingNetwork == "" || s.RoutingNetwork == "educraft-docker_app-network" {
		return fmt.Errorf("invalid deployment networks")
	}
	if strings.ContainsAny(s.WebAlias, "/\\ ") {
		return fmt.Errorf("invalid web alias")
	}
	if !filepath.IsAbs(s.DeploymentRoot) || !filepath.IsAbs(s.DeploymentDir) || !filepath.IsAbs(s.ComposePath) {
		return fmt.Errorf("deployment paths must be absolute")
	}
	rel, err := filepath.Rel(s.DeploymentRoot, s.DeploymentDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("deployment directory escapes root")
	}
	if filepath.Dir(s.ComposePath) != s.DeploymentDir {
		return fmt.Errorf("compose path must be inside deployment directory")
	}
	if info, err := os.Lstat(s.DeploymentRoot); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("deployment root cannot be a symlink")
	}
	if info, err := os.Lstat(s.DeploymentDir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("deployment directory cannot be a symlink")
	}
	for _, path := range []string{s.StoragePath, s.BootstrapPath} {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("deployment mount paths must be absolute")
		}
		rel, err := filepath.Rel(s.DeploymentDir, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("deployment mount path escapes deployment directory")
		}
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("deployment mount path cannot be a symlink")
		}
	}
	if s.AppHealthCheck != "php artisan about --only=environment >/dev/null" {
		return fmt.Errorf("unapproved application health check")
	}
	if s.WebHealthCheck != "wget -qO- http://127.0.0.1/health >/dev/null" {
		return fmt.Errorf("unapproved web health check")
	}
	return nil
}
func imageDigest(v string) bool {
	if strings.TrimSpace(v) != v || strings.ContainsAny(v, "\r\n\t '\"\\") {
		return false
	}
	p := strings.Split(v, "@sha256:")
	if len(p) != 2 || p[0] == "" || len(p[1]) != 64 {
		return false
	}
	for _, r := range p[0] {
		if !(r == '/' || r == ':' || r == '.' || r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	for _, r := range p[1] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}
