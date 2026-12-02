package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	CentralURL             string
	ProvisionerID          string
	ProvisionerSecret      string
	PollInterval           time.Duration
	LeaseInterval          time.Duration
	DryRun                 bool
	ApplyEnabled           bool
	DeploymentRoot         string
	AllowedDomains         []string
	NginxSchoolConfigDir   string
	ProjectPrefix          string
	RoutingNetwork         string
	HostExecutorSocketPath string
	HostExecutorMemoryMB   int
	HostExecutorCPUs       int
}

func Load() (Config, error) {
	c := Config{
		CentralURL:           strings.TrimRight(strings.TrimSpace(os.Getenv("CENTRAL_API_URL")), "/"),
		ProvisionerID:        strings.TrimSpace(os.Getenv("PROVISIONER_ID")),
		ProvisionerSecret:    os.Getenv("PROVISIONER_SECRET"),
		PollInterval:         10 * time.Second,
		LeaseInterval:        60 * time.Second,
		DryRun:               os.Getenv("PROVISIONER_DRY_RUN") != "false",
		ApplyEnabled:         os.Getenv("PROVISIONER_APPLY_ENABLED") == "true",
		DeploymentRoot:       os.Getenv("PROVISIONER_DEPLOYMENT_ROOT"),
		AllowedDomains:       split(os.Getenv("PROVISIONER_ALLOWED_DOMAINS")),
		NginxSchoolConfigDir: strings.TrimSpace(os.Getenv("PROVISIONER_NGINX_SCHOOL_CONFIG_DIR")),
		ProjectPrefix:        strings.TrimSpace(os.Getenv("PROVISIONER_PROJECT_PREFIX")), RoutingNetwork: strings.TrimSpace(os.Getenv("PROVISIONER_ROUTING_NETWORK")),
		HostExecutorSocketPath: strings.TrimSpace(os.Getenv("PROVISIONER_HOST_EXECUTOR_SOCKET")),
		HostExecutorMemoryMB:   512, HostExecutorCPUs: 1,
	}
	if value := os.Getenv("PROVISIONER_POLL_INTERVAL"); value != "" {
		if d, err := time.ParseDuration(value); err == nil {
			c.PollInterval = d
		}
	}
	if value := os.Getenv("PROVISIONER_LEASE_INTERVAL"); value != "" {
		if d, err := time.ParseDuration(value); err == nil {
			c.LeaseInterval = d
		}
	}
	if value := os.Getenv("PROVISIONER_HOST_EXECUTOR_MEMORY_MB"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 {
			return c, errors.New("PROVISIONER_HOST_EXECUTOR_MEMORY_MB is invalid")
		}
		c.HostExecutorMemoryMB = n
	}
	if value := os.Getenv("PROVISIONER_HOST_EXECUTOR_CPUS"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 {
			return c, errors.New("PROVISIONER_HOST_EXECUTOR_CPUS is invalid")
		}
		c.HostExecutorCPUs = n
	}
	if value := os.Getenv("PROVISIONER_DRY_RUN"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return c, errors.New("PROVISIONER_DRY_RUN must be true or false")
		}
		c.DryRun = parsed
	}
	if c.CentralURL == "" || c.ProvisionerID == "" || c.ProvisionerSecret == "" {
		return c, errors.New("CENTRAL_API_URL, PROVISIONER_ID and PROVISIONER_SECRET are required")
	}
	if c.PollInterval <= 0 || c.LeaseInterval <= 0 || c.LeaseInterval >= 5*time.Minute {
		return c, errors.New("poll and lease intervals are invalid")
	}
	if c.DryRun && c.DeploymentRoot == "" {
		c.DeploymentRoot = "./provisioner-work"
	}
	if !c.DryRun && c.DeploymentRoot == "" {
		return c, errors.New("PROVISIONER_DEPLOYMENT_ROOT is required when dry-run is disabled")
	}
	if c.ApplyEnabled && !filepath.IsAbs(c.DeploymentRoot) {
		return c, errors.New("PROVISIONER_DEPLOYMENT_ROOT must be absolute for apply mode")
	}
	if c.ApplyEnabled && c.DryRun {
		return c, errors.New("PROVISIONER_APPLY_ENABLED=true requires PROVISIONER_DRY_RUN=false")
	}
	if c.ApplyEnabled && len(c.AllowedDomains) == 0 {
		return c, errors.New("PROVISIONER_ALLOWED_DOMAINS is required for apply mode")
	}
	if c.ApplyEnabled && c.NginxSchoolConfigDir == "" {
		return c, errors.New("PROVISIONER_NGINX_SCHOOL_CONFIG_DIR is required for apply mode")
	}
	return c, nil
}

func split(value string) []string {
	var result []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}
