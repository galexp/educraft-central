package dockerhelper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RootlessEvidenceConfig is an explicit, disposable-VM-only input. It is not
// a Docker daemon configuration and never starts services or changes state.
type RootlessEvidenceConfig struct {
	MarkerPath                 string                  `json:"marker_path"`
	MarkerValue                string                  `json:"marker_value"`
	DaemonPIDFile              string                  `json:"daemon_pid_file"`
	ExpectedDaemonCommand      string                  `json:"expected_daemon_command"`
	RequireNamespaceSeparation bool                    `json:"require_namespace_separation"`
	Spec                       RootlessEnvironmentSpec `json:"spec"`
}

type EvidenceCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type RootlessEvidenceReport struct {
	SchemaVersion int             `json:"schema_version"`
	Level         string          `json:"level"`
	Ready         bool            `json:"ready"`
	GeneratedAt   time.Time       `json:"generated_at"`
	Checks        []EvidenceCheck `json:"checks"`
}

func (c RootlessEvidenceConfig) Validate() error {
	if c.MarkerPath == "" || !filepath.IsAbs(c.MarkerPath) || c.MarkerValue == "" || !safeMeta(c.MarkerValue) {
		return fmt.Errorf("explicit disposable VM marker is required")
	}
	if c.DaemonPIDFile == "" || !filepath.IsAbs(c.DaemonPIDFile) {
		return fmt.Errorf("absolute daemon PID file is required")
	}
	if c.ExpectedDaemonCommand != "dockerd-rootless" && c.ExpectedDaemonCommand != "dockerd-rootless.sh" {
		return fmt.Errorf("expected rootless daemon command is required")
	}
	if !c.RequireNamespaceSeparation {
		return fmt.Errorf("namespace separation is required for Level 2")
	}
	if err := c.Spec.Validate(); err != nil {
		return fmt.Errorf("rootless environment: %w", err)
	}
	if pathsOverlap(c.MarkerPath, c.Spec.DataRoot) || pathsOverlap(c.MarkerPath, c.Spec.RuntimeDir) || pathsOverlap(c.DaemonPIDFile, c.Spec.DataRoot) {
		return fmt.Errorf("evidence metadata overlaps daemon state")
	}
	return nil
}

func DecodeRootlessEvidenceConfig(data []byte) (RootlessEvidenceConfig, error) {
	if len(data) > 64<<10 {
		return RootlessEvidenceConfig{}, fmt.Errorf("evidence configuration is too large")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var c RootlessEvidenceConfig
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("invalid evidence configuration: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return c, fmt.Errorf("trailing evidence configuration")
		}
		return c, fmt.Errorf("invalid trailing evidence configuration: %w", err)
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	return c, nil
}

func verifyDisposableMarker(c RootlessEvidenceConfig) error {
	info, err := os.Lstat(c.MarkerPath)
	if err != nil {
		return fmt.Errorf("disposable marker unavailable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("disposable marker is unsafe")
	}
	if err := verifyMarkerOwnership(c.MarkerPath); err != nil {
		return err
	}
	b, err := os.ReadFile(c.MarkerPath)
	if err != nil || strings.TrimSpace(string(b)) != c.MarkerValue {
		return fmt.Errorf("disposable marker does not match")
	}
	return nil
}

// RunRootlessEvidence performs read-only checks. It never starts Docker,
// creates resources, invokes a shell, or falls back to a default context.
func RunRootlessEvidence(ctx context.Context, c RootlessEvidenceConfig) RootlessEvidenceReport {
	r := RootlessEvidenceReport{SchemaVersion: 1, Level: "2", GeneratedAt: time.Now().UTC(), Checks: []EvidenceCheck{
		{Name: "configuration", Status: "unverified"}, {Name: "disposable_marker", Status: "unverified"},
		{Name: "verifier_identity", Status: "unverified"}, {Name: "ambient_docker_configuration", Status: "unverified"},
		{Name: "process_and_namespaces", Status: "unverified"}, {Name: "docker_daemon_identity", Status: "unverified"},
		{Name: "rootless_environment_contract", Status: "unverified"}, {Name: "protected_resource_network_probe", Status: "unverified"},
	}}
	add := func(name, status, detail string) {
		for i := range r.Checks {
			if r.Checks[i].Name == name {
				r.Checks[i].Status, r.Checks[i].Detail = status, detail
				return
			}
		}
	}
	if err := c.Validate(); err != nil {
		add("configuration", "failed", err.Error())
		return r
	}
	add("configuration", "passed", "strict disposable evidence configuration accepted")
	if err := verifyDisposableMarker(c); err != nil {
		add("disposable_marker", "failed", err.Error())
		return r
	}
	add("disposable_marker", "passed", "explicit marker matched")
	if os.Geteuid() == 0 {
		add("verifier_identity", "failed", "root verifier is prohibited")
		return r
	}
	if uint32(os.Geteuid()) != c.Spec.ServiceUID || uint32(os.Getegid()) != c.Spec.ServiceGID {
		add("verifier_identity", "failed", "verifier UID/GID does not match daemon service identity")
		return r
	}
	add("verifier_identity", "passed", "non-root verifier matches service UID/GID")
	if os.Getenv("DOCKER_HOST") != "" || os.Getenv("DOCKER_CONTEXT") != "" {
		add("ambient_docker_configuration", "failed", "DOCKER_HOST and DOCKER_CONTEXT must be empty")
		return r
	}
	add("ambient_docker_configuration", "passed", "no ambient Docker endpoint configured")
	obs, err := observeRootlessProcess(ctx, c)
	if err != nil {
		add("process_and_namespaces", "failed", redactEvidenceDetail(err.Error(), c))
		return r
	}
	add("process_and_namespaces", "passed", "daemon PID, command, credentials and namespaces independently observed")
	add("docker_daemon_identity", "passed", "fixed read-only Docker API identity probe matched the pinned daemon ID")
	if err := VerifyRootlessEnvironment(c.Spec, obs); err != nil {
		add("rootless_environment_contract", "failed", err.Error())
		return r
	}
	add("rootless_environment_contract", "passed", "independent OS and daemon observations satisfy the Level 1 contract")
	add("protected_resource_network_probe", "unverified", "requires a separately configured disposable-VM firewall probe")
	return r
}

func redactEvidenceDetail(detail string, c RootlessEvidenceConfig) string {
	for _, value := range []string{c.MarkerPath, c.DaemonPIDFile, c.Spec.SocketPath, c.Spec.DataRoot, c.Spec.RuntimeDir} {
		if value != "" {
			detail = strings.ReplaceAll(detail, value, "<configured-path>")
		}
	}
	return detail
}
