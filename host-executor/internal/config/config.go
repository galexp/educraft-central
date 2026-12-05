package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	SocketPath              string
	DeploymentRoot          string
	RoutingNetwork          string
	AllowedUIDs             map[uint32]bool
	AllowedGIDs             map[uint32]bool
	AppImages               map[string]bool
	WebImages               map[string]bool
	MaxMemoryMB             int
	MaxCPUs                 int
	AuditLogPath            string
	ServiceUser             string
	PeerPolicy              string
	StatePath               string
	OperationSigningKey     string
	OperationSigningKeyID   string
	DockerHelperSocket      string
	DockerSigningKey        string
	DockerSigningKeyID      string
	AuthorizedProjects      map[string]bool
	DBHelperSocket          string
	DBSigningKey            string
	DBSigningKeyID          string
	CertificateHelperSocket string
	CertificateSigningKey   string
	CertificateSigningKeyID string
	MaxRequestsPerMinute    int
	MaxConcurrentOperations int
}

func Load() (Config, error) {
	c := Config{
		SocketPath:     strings.TrimSpace(os.Getenv("HOST_EXECUTOR_SOCKET")),
		DeploymentRoot: strings.TrimSpace(os.Getenv("HOST_EXECUTOR_DEPLOYMENT_ROOT")),
		RoutingNetwork: strings.TrimSpace(os.Getenv("HOST_EXECUTOR_ROUTING_NETWORK")),
		AllowedUIDs:    map[uint32]bool{},
		AllowedGIDs:    map[uint32]bool{},
		AppImages:      parseSet(os.Getenv("HOST_EXECUTOR_APP_IMAGES")),
		WebImages:      parseSet(os.Getenv("HOST_EXECUTOR_WEB_IMAGES")),
		AuditLogPath:   strings.TrimSpace(os.Getenv("HOST_EXECUTOR_AUDIT_LOG")),
		ServiceUser:    strings.TrimSpace(os.Getenv("HOST_EXECUTOR_SERVICE_USER")),
		PeerPolicy:     strings.TrimSpace(os.Getenv("HOST_EXECUTOR_PEER_POLICY")),
		StatePath:      strings.TrimSpace(os.Getenv("HOST_EXECUTOR_STATE_PATH")), OperationSigningKey: os.Getenv("HOST_EXECUTOR_OPERATION_SIGNING_KEY"), OperationSigningKeyID: strings.TrimSpace(os.Getenv("HOST_EXECUTOR_OPERATION_SIGNING_KEY_ID")), DockerHelperSocket: strings.TrimSpace(os.Getenv("HOST_EXECUTOR_DOCKER_HELPER_SOCKET")), DockerSigningKey: os.Getenv("HOST_EXECUTOR_DOCKER_SIGNING_KEY"), DockerSigningKeyID: strings.TrimSpace(os.Getenv("HOST_EXECUTOR_DOCKER_SIGNING_KEY_ID")), MaxRequestsPerMinute: 60, MaxConcurrentOperations: 4,
		AuthorizedProjects: parseSet(os.Getenv("HOST_EXECUTOR_AUTHORIZED_PROJECTS")),
		MaxMemoryMB:        2048,
		MaxCPUs:            4,
	}
	c.CertificateHelperSocket = strings.TrimSpace(os.Getenv("HOST_EXECUTOR_CERT_HELPER_SOCKET"))
	c.CertificateSigningKey = os.Getenv("HOST_EXECUTOR_CERT_SIGNING_KEY")
	c.CertificateSigningKeyID = strings.TrimSpace(os.Getenv("HOST_EXECUTOR_CERT_SIGNING_KEY_ID"))
	c.DBHelperSocket = strings.TrimSpace(os.Getenv("HOST_EXECUTOR_DB_HELPER_SOCKET"))
	c.DBSigningKey = os.Getenv("HOST_EXECUTOR_DB_SIGNING_KEY")
	c.DBSigningKeyID = strings.TrimSpace(os.Getenv("HOST_EXECUTOR_DB_SIGNING_KEY_ID"))
	if c.PeerPolicy == "" {
		c.PeerPolicy = "all"
	}
	var err error
	if c.AllowedUIDs, err = parseIDs(os.Getenv("HOST_EXECUTOR_ALLOWED_UIDS")); err != nil {
		return c, err
	}
	if c.AllowedGIDs, err = parseIDs(os.Getenv("HOST_EXECUTOR_ALLOWED_GIDS")); err != nil {
		return c, err
	}
	if v := os.Getenv("HOST_EXECUTOR_MAX_MEMORY_MB"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return c, fmt.Errorf("invalid max memory")
		}
		c.MaxMemoryMB = n
	}
	if v := os.Getenv("HOST_EXECUTOR_MAX_CPUS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return c, fmt.Errorf("invalid max cpus")
		}
		c.MaxCPUs = n
	}
	if v := os.Getenv("HOST_EXECUTOR_MAX_REQUESTS_PER_MINUTE"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n <= 0 {
			return c, fmt.Errorf("invalid request rate")
		}
		c.MaxRequestsPerMinute = n
	}
	if v := os.Getenv("HOST_EXECUTOR_MAX_CONCURRENT_OPERATIONS"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n <= 0 {
			return c, fmt.Errorf("invalid concurrency limit")
		}
		c.MaxConcurrentOperations = n
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	if c.SocketPath == "" || !filepath.IsAbs(c.SocketPath) {
		return fmt.Errorf("absolute executor socket path is required")
	}
	if c.DeploymentRoot == "" || !filepath.IsAbs(c.DeploymentRoot) {
		return fmt.Errorf("absolute deployment root is required")
	}
	if c.RoutingNetwork == "" || c.RoutingNetwork == "educraft-docker_app-network" {
		return fmt.Errorf("approved routing network is required")
	}
	if len(c.AllowedUIDs) == 0 && len(c.AllowedGIDs) == 0 {
		return fmt.Errorf("allowed UID or GID policy is required")
	}
	if c.AllowedUIDs[0] || c.AllowedGIDs[0] {
		return fmt.Errorf("root peer credentials are not allowed")
	}
	if len(c.AppImages) == 0 || len(c.WebImages) == 0 {
		return fmt.Errorf("non-empty image allowlists are required")
	}
	for image := range c.AppImages {
		if !validDigest(image) {
			return fmt.Errorf("invalid app image allowlist entry")
		}
	}
	for image := range c.WebImages {
		if !validDigest(image) {
			return fmt.Errorf("invalid web image allowlist entry")
		}
	}
	if c.MaxMemoryMB <= 0 || c.MaxCPUs <= 0 {
		return fmt.Errorf("resource limits must be positive")
	}
	if c.AuditLogPath == "" || !filepath.IsAbs(c.AuditLogPath) {
		return fmt.Errorf("absolute audit log path is required")
	}
	if c.ServiceUser == "" || c.ServiceUser == "root" {
		return fmt.Errorf("dedicated non-root service user is required")
	}
	if c.PeerPolicy != "" && c.PeerPolicy != "all" && c.PeerPolicy != "any" {
		return fmt.Errorf("peer policy must be all or any")
	}
	if c.OperationSigningKeyID == "" {
		c.OperationSigningKeyID = "active"
	}
	return nil
}

func (c Config) EffectivePeerPolicy() string {
	if c.PeerPolicy == "" {
		return "all"
	}
	return c.PeerPolicy
}

func parseSet(value string) map[string]bool {
	out := map[string]bool{}
	for _, v := range strings.Split(value, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out[v] = true
		}
	}
	return out
}
func parseIDs(value string) (map[uint32]bool, error) {
	out := map[uint32]bool{}
	for _, v := range strings.Split(value, ",") {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid peer ID %q", v)
		}
		out[uint32(n)] = true
	}
	return out, nil
}

func validDigest(value string) bool {
	p := strings.Split(value, "@sha256:")
	if len(p) != 2 || p[0] == "" || len(p[1]) != 64 {
		return false
	}
	for _, r := range p[1] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
