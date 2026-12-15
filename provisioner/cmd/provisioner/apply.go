package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/techknights/educraft360-central/provisioner/internal/config"
	"github.com/techknights/educraft360-central/provisioner/internal/infra"
	"github.com/techknights/educraft360-central/provisioner/internal/jobs"
)

// buildApplyAdapters is deliberately fail-closed: missing privilege boundaries,
// certificate signing material, or Nginx commands never degrade into a no-op.
func buildApplyAdapters(cfg config.Config) (jobs.AdapterSet, error) {
	if !cfg.ApplyEnabled || cfg.DryRun {
		return jobs.AdapterSet{}, errors.New("apply requires explicit enablement and dry-run=false")
	}
	required := []string{"PROVISIONER_HOST_EXECUTOR_SOCKET", "PROVISIONER_CERT_HELPER_SOCKET", "PROVISIONER_CERT_HELPER_KEY_ID", "PROVISIONER_CERT_HELPER_SIGNING_KEY", "PROVISIONER_CERTIFICATE_DIRECTORY", "PROVISIONER_NGINX_VALIDATE_COMMAND", "PROVISIONER_NGINX_RELOAD_COMMAND", "PROVISIONER_ROOTLESS_SOCKET", "PROVISIONER_ROOTLESS_DATA_ROOT", "PROVISIONER_ROOTLESS_RUNTIME_DIR"}
	for _, name := range required {
		if strings.TrimSpace(os.Getenv(name)) == "" {
			return jobs.AdapterSet{}, fmt.Errorf("missing required apply configuration: %s", name)
		}
	}
	if cfg.HostExecutorSocketPath == "" {
		return jobs.AdapterSet{}, errors.New("Host Executor socket not configured")
	}
	certSocket := os.Getenv("PROVISIONER_CERT_HELPER_SOCKET")
	certRoot := os.Getenv("PROVISIONER_CERTIFICATE_DIRECTORY")
	for _, path := range []string{cfg.DeploymentRoot, cfg.NginxSchoolConfigDir, cfg.HostExecutorSocketPath, certSocket, certRoot} {
		if !filepath.IsAbs(path) {
			return jobs.AdapterSet{}, fmt.Errorf("apply path must be absolute: %s", path)
		}
	}
	// Never allow staging certificate material in production apply mode.
	if strings.Contains(strings.ToLower(certRoot), "staging") {
		return jobs.AdapterSet{}, errors.New("staging certificate root cannot be used in production")
	}
	key := []byte(os.Getenv("PROVISIONER_CERT_HELPER_SIGNING_KEY"))
	if len(key) < 32 {
		return jobs.AdapterSet{}, errors.New("certificate helper signing key must contain at least 32 bytes")
	}
	uid, err := strconv.Atoi(os.Getenv("PROVISIONER_FILESYSTEM_UID"))
	if err != nil || uid < 0 {
		return jobs.AdapterSet{}, errors.New("valid PROVISIONER_FILESYSTEM_UID required")
	}
	gid, err := strconv.Atoi(os.Getenv("PROVISIONER_FILESYSTEM_GID"))
	if err != nil || gid < 0 {
		return jobs.AdapterSet{}, errors.New("valid PROVISIONER_FILESYSTEM_GID required")
	}
	docker, err := infra.NewHostExecutorBoundaryDocker(cfg.HostExecutorSocketPath, 25*time.Second)
	if err != nil {
		return jobs.AdapterSet{}, fmt.Errorf("docker boundary: %w", err)
	}
	database, err := infra.NewHostExecutorDatabase(cfg.HostExecutorSocketPath, 25*time.Second)
	if err != nil {
		return jobs.AdapterSet{}, fmt.Errorf("database boundary: %w", err)
	}
	proxy := &infra.NginxProxy{SchoolConfigDir: cfg.NginxSchoolConfigDir, ValidateCommand: os.Getenv("PROVISIONER_NGINX_VALIDATE_COMMAND"), ReloadCommand: os.Getenv("PROVISIONER_NGINX_RELOAD_COMMAND"), Runner: infra.OSCommandRunner{}}
	return jobs.AdapterSet{
		Filesystem: infra.SecureFilesystem{Root: cfg.DeploymentRoot, UID: uid, GID: gid},
		Database:   database, Docker: docker, Proxy: proxy,
		Certificates: infra.CertificateHelper{Socket: certSocket, KeyID: os.Getenv("PROVISIONER_CERT_HELPER_KEY_ID"), SigningKey: key, CertRoot: certRoot},
		Health:       infra.HTTPHealth{},
		Preflight:    infra.ReadOnlyCoexistencePreflight{Config: productionPreflightConfig().Coexistence},
	}, nil
}
