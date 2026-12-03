package dockerhelper

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// MutationExecutor is intentionally injected by the restricted Docker helper
// process. A nil executor keeps the service validation-only and fail-closed.
type MutationExecutor interface {
	Execute(context.Context, DockerOperationEnvelope, DockerValidationResult) (MutationExecutionResult, error)
}

type MutationExecutionResult struct {
	State string `json:"state"`
	Ready bool   `json:"ready"`
}

// ServiceConfig contains only the policy and local-service settings needed by
// the read-only helper. It intentionally has no Docker endpoint or socket.
type ServiceConfig struct {
	SocketPath, StatePath, AuditPath, ServiceUser string
	AllowedUIDs, AllowedGIDs                      map[uint32]bool
	PeerPolicy                                    string
	MaxConcurrent, MaxPerMinute                   int
	Policy                                        Policy
	MutationExecutor                              MutationExecutor
}

func LoadServiceConfig() (ServiceConfig, error) {
	c := ServiceConfig{
		SocketPath:  strings.TrimSpace(os.Getenv("DOCKER_HELPER_SOCKET")),
		StatePath:   strings.TrimSpace(os.Getenv("DOCKER_HELPER_STATE")),
		AuditPath:   strings.TrimSpace(os.Getenv("DOCKER_HELPER_AUDIT")),
		ServiceUser: strings.TrimSpace(os.Getenv("DOCKER_HELPER_SERVICE_USER")),
		AllowedUIDs: map[uint32]bool{}, AllowedGIDs: map[uint32]bool{},
		PeerPolicy: "all", MaxConcurrent: 2, MaxPerMinute: 60,
		Policy: Policy{ProjectPrefix: ProjectPrefix,
			ApprovedRoutingNetwork: strings.TrimSpace(os.Getenv("DOCKER_HELPER_ROUTING_NETWORK")),
			DeploymentRoot:         strings.TrimSpace(os.Getenv("DOCKER_HELPER_DEPLOYMENT_ROOT")),
			ApprovedAppImages:      parseImages(os.Getenv("DOCKER_HELPER_APP_IMAGES")),
			ApprovedWebImages:      parseImages(os.Getenv("DOCKER_HELPER_WEB_IMAGES")),
			SigningKey:             os.Getenv("DOCKER_HELPER_SIGNING_KEY"),
			SigningKeyID:           strings.TrimSpace(os.Getenv("DOCKER_HELPER_SIGNING_KEY_ID")),
			MaxMemoryMB:            2048, MaxCPUs: 4, MaxPids: 512, MaxLogBytes: 1 << 20, MaxOperationTimeoutSec: 120},
	}
	var err error
	if c.AllowedUIDs, err = parseIDs(os.Getenv("DOCKER_HELPER_ALLOWED_UIDS")); err != nil {
		return c, err
	}
	if c.AllowedGIDs, err = parseIDs(os.Getenv("DOCKER_HELPER_ALLOWED_GIDS")); err != nil {
		return c, err
	}
	if v := strings.TrimSpace(os.Getenv("DOCKER_HELPER_PEER_POLICY")); v != "" {
		c.PeerPolicy = v
	}
	if v := os.Getenv("DOCKER_HELPER_MAX_CONCURRENT"); v != "" {
		c.MaxConcurrent, err = strconv.Atoi(v)
		if err != nil {
			return c, fmt.Errorf("invalid concurrency")
		}
	}
	if v := os.Getenv("DOCKER_HELPER_MAX_PER_MINUTE"); v != "" {
		c.MaxPerMinute, err = strconv.Atoi(v)
		if err != nil {
			return c, fmt.Errorf("invalid rate")
		}
	}
	if c.Policy.SigningKeyID == "" {
		c.Policy.SigningKeyID = "active"
	}
	// Mutation wiring is deliberately opt-in. Enabling it requires a pinned
	// rootless daemon and independently collected evidence; an environment flag
	// alone can never enable Docker access.
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DOCKER_HELPER_APPLY_ENABLED")), "true") {
		socket := strings.TrimSpace(os.Getenv("DOCKER_HELPER_DOCKER_SOCKET"))
		daemonID := strings.TrimSpace(os.Getenv("DOCKER_HELPER_DAEMON_ID"))
		evidencePath := strings.TrimSpace(os.Getenv("DOCKER_HELPER_EVIDENCE_CONFIG"))
		if socket == "" || daemonID == "" || evidencePath == "" {
			return c, fmt.Errorf("Docker mutation requires pinned daemon and evidence configuration")
		}
		data, readErr := os.ReadFile(evidencePath)
		if readErr != nil {
			return c, fmt.Errorf("Docker evidence configuration unavailable: %w", readErr)
		}
		evidence, decodeErr := DecodeRootlessEvidenceConfig(data)
		if decodeErr != nil {
			return c, fmt.Errorf("Docker evidence configuration invalid: %w", decodeErr)
		}
		c.MutationExecutor, err = NewEngineMutationExecutor(EngineMutationConfig{
			SocketPath: socket, ExpectedDaemonID: daemonID, Timeout: 20 * time.Second,
			Environment: fileRootlessVerifier{config: evidence},
		})
		if err != nil {
			return c, fmt.Errorf("Docker mutation executor unavailable: %w", err)
		}
	}
	return c, c.Validate()
}

// fileRootlessVerifier is a read-only evidence gate. It never starts Docker
// and deliberately requires every Level 2 check to pass before mutations.
type fileRootlessVerifier struct{ config RootlessEvidenceConfig }

func (v fileRootlessVerifier) Verify(ctx context.Context) error {
	report := RunRootlessEvidence(ctx, v.config)
	if !report.Ready {
		return fmt.Errorf("independent rootless evidence is not ready")
	}
	for _, check := range report.Checks {
		if check.Status != "passed" {
			return fmt.Errorf("rootless evidence check %s is %s", check.Name, check.Status)
		}
	}
	return nil
}

func (c ServiceConfig) Validate() error {
	for name, path := range map[string]string{"socket": c.SocketPath, "state": c.StatePath, "audit": c.AuditPath, "deployment root": c.Policy.DeploymentRoot} {
		if path == "" || !filepath.IsAbs(path) {
			return fmt.Errorf("absolute %s path is required", name)
		}
	}
	if c.ServiceUser == "" || c.ServiceUser == "root" {
		return fmt.Errorf("dedicated non-root service user is required")
	}
	if len(c.AllowedUIDs) == 0 && len(c.AllowedGIDs) == 0 {
		return fmt.Errorf("peer allowlist is required")
	}
	if c.AllowedUIDs[0] || c.AllowedGIDs[0] {
		return fmt.Errorf("root peer is not allowed")
	}
	if c.PeerPolicy != "all" && c.PeerPolicy != "any" {
		return fmt.Errorf("peer policy must be all or any")
	}
	if c.MaxConcurrent <= 0 || c.MaxPerMinute <= 0 {
		return fmt.Errorf("limits must be positive")
	}
	if err := ValidatePolicy(c.Policy); err != nil {
		return err
	}
	return nil
}

func parseImages(v string) map[string]bool {
	out := map[string]bool{}
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out[item] = true
		}
	}
	return out
}
func parseIDs(v string) (map[uint32]bool, error) {
	out := map[uint32]bool{}
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		n, err := strconv.ParseUint(item, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid peer id")
		}
		out[uint32(n)] = true
	}
	return out, nil
}
