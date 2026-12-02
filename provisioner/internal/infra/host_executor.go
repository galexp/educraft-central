package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrExecutorUnavailable  = errors.New("host executor is unavailable")
	ErrExecutorUnauthorized = errors.New("host executor authorization failed")
)

type HostExecutorClient struct {
	SocketPath                  string
	MemoryMB                    int
	CPUs                        int
	DialTimeout, RequestTimeout time.Duration
}

type HostExecutorRequest struct {
	RequestID      string `json:"request_id"`
	IdempotencyKey string `json:"idempotency_key"`
	Operation      string `json:"operation"`
	ProjectName    string `json:"project_name"`
	DeploymentSlug string `json:"deployment_slug"`
	AppImage       string `json:"app_image"`
	WebImage       string `json:"web_image"`
	RoutingNetwork string `json:"routing_network"`
	DeploymentRoot string `json:"deployment_root"`
	DeploymentDir  string `json:"deployment_dir"`
	ComposePath    string `json:"compose_path"`
	StoragePath    string `json:"storage_path"`
	BootstrapPath  string `json:"bootstrap_path"`
	MemoryMB       int    `json:"memory_mb"`
	CPUs           int    `json:"cpus"`
}
type HostExecutorPlan struct {
	RequestID      string    `json:"request_id"`
	IdempotencyKey string    `json:"idempotency_key"`
	ProjectName    string    `json:"project_name"`
	PrivateNetwork string    `json:"private_network"`
	WebAlias       string    `json:"web_alias"`
	DeploymentDir  string    `json:"deployment_dir"`
	ComposePath    string    `json:"compose_path"`
	AppImage       string    `json:"app_image"`
	WebImage       string    `json:"web_image"`
	RoutingNetwork string    `json:"routing_network"`
	MemoryMB       int       `json:"memory_mb"`
	CPUs           int       `json:"cpus"`
	DryRun         bool      `json:"dry_run"`
	ValidatedAt    time.Time `json:"validated_at"`
}
type HostExecutorResponse struct {
	RequestID string           `json:"request_id"`
	Valid     bool             `json:"valid"`
	DryRun    bool             `json:"dry_run"`
	Plan      HostExecutorPlan `json:"plan"`
	Error     string           `json:"error"`
}

func NewHostExecutorClient(socketPath string, memoryMB, cpus int) (*HostExecutorClient, error) {
	if socketPath == "" || !filepath.IsAbs(socketPath) || memoryMB <= 0 || cpus <= 0 {
		return nil, fmt.Errorf("host executor socket and resource limits are required")
	}
	if err := validateExecutorSocket(socketPath); err != nil {
		return nil, err
	}
	return &HostExecutorClient{SocketPath: socketPath, MemoryMB: memoryMB, CPUs: cpus, DialTimeout: 2 * time.Second, RequestTimeout: 10 * time.Second}, nil
}

func (c *HostExecutorClient) Validate(ctx context.Context, spec DeploymentSpec, requestID, idempotencyKey string) (HostExecutorResponse, error) {
	if c == nil || c.SocketPath == "" {
		return HostExecutorResponse{}, ErrExecutorUnavailable
	}
	if err := ValidateDeploymentSpec(spec); err != nil {
		return HostExecutorResponse{}, fmt.Errorf("local deployment validation failed: %w", err)
	}
	if !safeID(requestID) || !safeID(idempotencyKey) {
		return HostExecutorResponse{}, fmt.Errorf("request ID and idempotency key are invalid")
	}
	if err := validateExecutorSocket(c.SocketPath); err != nil {
		return HostExecutorResponse{}, fmt.Errorf("%w: %v", ErrExecutorUnavailable, err)
	}
	req := HostExecutorRequest{RequestID: requestID, IdempotencyKey: idempotencyKey, Operation: "validate_deployment", ProjectName: spec.ProjectName, DeploymentSlug: spec.ProjectName[len(TrustedProjectPrefix):], AppImage: spec.AppImage, WebImage: spec.WebImage, RoutingNetwork: spec.RoutingNetwork, DeploymentRoot: spec.DeploymentRoot, DeploymentDir: spec.DeploymentDir, ComposePath: spec.ComposePath, StoragePath: spec.StoragePath, BootstrapPath: spec.BootstrapPath, MemoryMB: c.MemoryMB, CPUs: c.CPUs}
	body, err := json.Marshal(req)
	if err != nil {
		return HostExecutorResponse{}, err
	}
	timeout := c.RequestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := c.httpClient()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, "http://host-executor/v1/deployments/validate", bytes.NewReader(body))
	if err != nil {
		return HostExecutorResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Request-ID", requestID)
	res, err := client.Do(httpReq)
	if err != nil {
		return HostExecutorResponse{}, fmt.Errorf("%w: %v", ErrExecutorUnavailable, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 8<<10))
		return HostExecutorResponse{}, ErrExecutorUnauthorized
	}
	const maxResponseBytes = 128 << 10
	limited := io.LimitReader(res.Body, maxResponseBytes+1)
	responseBody, err := io.ReadAll(limited)
	if err != nil {
		return HostExecutorResponse{}, fmt.Errorf("read host executor response: %w", err)
	}
	if len(responseBody) > maxResponseBytes {
		return HostExecutorResponse{}, fmt.Errorf("host executor response exceeds size limit")
	}
	var out HostExecutorResponse
	dec := json.NewDecoder(bytes.NewReader(responseBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return HostExecutorResponse{}, fmt.Errorf("malformed host executor response: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return HostExecutorResponse{}, fmt.Errorf("host executor response contains trailing data")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if out.Error != "" {
			return out, fmt.Errorf("host executor rejected request: %s", out.Error)
		}
		return out, fmt.Errorf("host executor returned HTTP %d", res.StatusCode)
	}
	if err := validateExecutorResponse(out, req); err != nil {
		return out, err
	}
	return out, nil
}

func validateExecutorResponse(out HostExecutorResponse, req HostExecutorRequest) error {
	if !out.Valid || !out.DryRun || out.Error != "" || out.RequestID != req.RequestID {
		return fmt.Errorf("host executor returned an invalid validation response")
	}
	p := out.Plan
	if p.RequestID != req.RequestID || p.IdempotencyKey != req.IdempotencyKey || p.ProjectName != req.ProjectName || p.PrivateNetwork != req.ProjectName+"_private" || p.WebAlias != req.ProjectName+"-web" || p.DeploymentDir != req.DeploymentDir || p.ComposePath != req.ComposePath || p.AppImage != req.AppImage || p.WebImage != req.WebImage || p.RoutingNetwork != req.RoutingNetwork || p.MemoryMB != req.MemoryMB || p.CPUs != req.CPUs || !p.DryRun || p.ValidatedAt.IsZero() {
		return fmt.Errorf("host executor returned an invalid deployment plan")
	}
	return nil
}
func (c *HostExecutorClient) httpClient() *http.Client {
	d := net.Dialer{Timeout: c.DialTimeout}
	return &http.Client{Timeout: c.RequestTimeout, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return d.DialContext(ctx, "unix", c.SocketPath)
	}}}
}
func safeID(v string) bool {
	if len(v) < 1 || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == ':' || r == '-') {
			return false
		}
	}
	return true
}

func validateExecutorSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("executor socket is unavailable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("executor socket cannot be a symlink")
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("executor socket path is not a Unix socket")
	}
	if strings.Contains(path, "\x00") {
		return fmt.Errorf("executor socket path is invalid")
	}
	return nil
}
