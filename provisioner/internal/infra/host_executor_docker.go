package infra

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// DockerEnvelopeSigner is implemented by the authenticated Provisioner
// signing boundary. The Provisioner never receives Docker socket access.
type DockerEnvelopeSigner interface {
	Sign(context.Context, DockerOperationEnvelope) (DockerOperationEnvelope, error)
}

type HostExecutorDocker struct {
	SocketPath     string
	Signer         DockerEnvelopeSigner
	BoundaryOnly   bool
	RequestTimeout time.Duration
	client         *http.Client
}

// NewHostExecutorBoundaryDocker uses the Host Executor authorization boundary
// and never accepts a Provisioner-held Docker signing key. The existing
// signed-client constructor remains for compatibility but is not the
// production wiring.
func NewHostExecutorBoundaryDocker(socket string, timeout time.Duration) (*HostExecutorDocker, error) {
	if !filepath.IsAbs(socket) || timeout <= 0 || timeout > 30*time.Second {
		return nil, fmt.Errorf("authenticated Host Executor socket and timeout are required")
	}
	if err := verifyExecutorSocketPath(socket); err != nil {
		return nil, err
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socket)
	}}
	return &HostExecutorDocker{SocketPath: socket, BoundaryOnly: true, RequestTimeout: timeout, client: &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type DockerOperationEnvelope struct {
	Version             int        `json:"version"`
	Nonce               string     `json:"nonce"`
	IdempotencyKey      string     `json:"idempotency_key"`
	ExpiresAt           time.Time  `json:"expires_at"`
	AuthorizedOperation string     `json:"authorized_operation"`
	PlanHash            string     `json:"plan_hash"`
	Plan                DockerPlan `json:"plan"`
	KeyID               string     `json:"key_id"`
	Signature           string     `json:"signature"`
}
type DockerPlan struct {
	Version       int             `json:"version"`
	SchoolSlug    string          `json:"school_slug"`
	ProjectName   string          `json:"project_name"`
	ProjectPrefix string          `json:"project_prefix"`
	AppImage      string          `json:"app_image"`
	WebImage      string          `json:"web_image"`
	Network       DockerNetwork   `json:"network"`
	App           DockerContainer `json:"app"`
	Web           DockerContainer `json:"web"`
	Volumes       []DockerVolume  `json:"volumes"`
	Resources     DockerResources `json:"resources"`
	DeploymentDir string          `json:"deployment_dir"`
	ComposePath   string          `json:"compose_path"`
}
type DockerNetwork struct {
	PrivateNetwork  string `json:"private_network"`
	PrivateInternal bool   `json:"private_internal"`
	RoutingNetwork  string `json:"routing_network"`
	WebAlias        string `json:"web_alias"`
}
type DockerContainer struct {
	Name        string        `json:"name"`
	Service     string        `json:"service"`
	Image       string        `json:"image"`
	Networks    []string      `json:"networks"`
	Aliases     []string      `json:"aliases"`
	HealthCheck DockerHealth  `json:"health_check"`
	Mounts      []DockerMount `json:"mounts"`
}
type DockerHealth struct {
	Command         string `json:"command"`
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	Retries         int    `json:"retries"`
}
type DockerMount struct {
	VolumeName string `json:"volume_name"`
	Target     string `json:"target"`
	ReadOnly   bool   `json:"read_only"`
}
type DockerVolume struct {
	Name       string            `json:"name"`
	Persistent bool              `json:"persistent"`
	Labels     map[string]string `json:"labels"`
}
type DockerResources struct {
	MemoryMB            int   `json:"memory_mb"`
	CPUs                int   `json:"cpus"`
	PidsLimit           int   `json:"pids_limit"`
	MaxLogBytes         int64 `json:"max_log_bytes"`
	OperationTimeoutSec int   `json:"operation_timeout_seconds"`
	ReadOnlyRootFS      bool  `json:"read_only_rootfs"`
	NoNewPrivileges     bool  `json:"no_new_privileges"`
}
type DockerMutationResponse struct {
	State string `json:"state"`
	Ready bool   `json:"ready"`
}

func NewHostExecutorDocker(socket string, signer DockerEnvelopeSigner, timeout time.Duration) (*HostExecutorDocker, error) {
	if signer == nil || !filepath.IsAbs(socket) || filepath.Clean(socket) == "/run/docker.sock" || filepath.Clean(socket) == "/var/run/docker.sock" {
		return nil, fmt.Errorf("authenticated Host Executor socket and signer are required")
	}
	if timeout <= 0 || timeout > 30*time.Second {
		return nil, fmt.Errorf("Docker helper request timeout is invalid")
	}
	if err := verifyExecutorSocketPath(socket); err != nil {
		return nil, err
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socket)
	}}
	return &HostExecutorDocker{SocketPath: socket, Signer: signer, RequestTimeout: timeout, client: &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (d *HostExecutorDocker) ValidateSpec(s DeploymentSpec) error {
	if d == nil {
		return fmt.Errorf("Host Executor Docker adapter is unavailable")
	}
	return ValidateDeploymentSpec(s)
}
func (d *HostExecutorDocker) ReconcileCompose(ctx context.Context, s DeploymentSpec, compose []byte) error {
	if err := d.ValidateSpec(s); err != nil {
		return err
	}
	expected, err := RenderCompose(s)
	if err != nil || !bytes.Equal(bytes.TrimSpace(compose), bytes.TrimSpace(expected)) {
		return fmt.Errorf("compose does not match approved deployment plan")
	}
	_, err = d.mutate(ctx, s, "start_school_deployment", "start")
	return err
}
func (d *HostExecutorDocker) Healthy(ctx context.Context, s DeploymentSpec) error {
	_, err := d.mutate(ctx, s, "inspect_school_deployment", "inspect")
	return err
}
func (d *HostExecutorDocker) Stop(ctx context.Context, s DeploymentSpec) error {
	_, err := d.mutate(ctx, s, "stop_school_containers", "mutate")
	return err
}
func (d *HostExecutorDocker) Recover(ctx context.Context, s DeploymentSpec) error {
	_, err := d.mutate(ctx, s, "recover_school_deployment", "recover")
	return err
}

func (d *HostExecutorDocker) mutate(ctx context.Context, s DeploymentSpec, operation, endpoint string) (DockerMutationResponse, error) {
	if d.BoundaryOnly {
		return d.mutateThroughExecutor(ctx, s, operation)
	}
	plan, err := dockerPlanFromSpec(s)
	if err != nil {
		return DockerMutationResponse{}, err
	}
	hash, err := canonicalDockerPlanHash(plan)
	if err != nil {
		return DockerMutationResponse{}, err
	}
	idempotency := s.ProjectName + ":" + operation
	nonceDigest := sha256.Sum256([]byte(idempotency))
	nonce := "nonce-" + hex.EncodeToString(nonceDigest[:16])
	env := DockerOperationEnvelope{Version: 1, Nonce: nonce, IdempotencyKey: idempotency, ExpiresAt: time.Now().UTC().Add(5 * time.Minute), AuthorizedOperation: operation, PlanHash: hash, Plan: plan}
	env, err = d.Signer.Sign(ctx, env)
	if err != nil {
		return DockerMutationResponse{}, fmt.Errorf("Docker operation signing failed: %w", err)
	}
	body, err := json.Marshal(env)
	if err != nil {
		return DockerMutationResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://host-executor/v1/docker/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return DockerMutationResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := d.client.Do(req)
	if err != nil {
		return DockerMutationResponse{}, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 128<<10+1))
	if err != nil {
		return DockerMutationResponse{}, err
	}
	if len(b) > 128<<10 {
		return DockerMutationResponse{}, fmt.Errorf("Host Executor response is too large")
	}
	var out DockerMutationResponse
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return out, fmt.Errorf("Host Executor rejected Docker operation: HTTP %d", res.StatusCode)
	}
	if out.State == "" || (operation == "start_school_deployment" && !out.Ready) || operation == "inspect_school_deployment" && !out.Ready {
		return out, fmt.Errorf("Docker operation did not reach the required lifecycle state")
	}
	return out, nil
}

func (d *HostExecutorDocker) mutateThroughExecutor(ctx context.Context, s DeploymentSpec, operation string) (DockerMutationResponse, error) {
	if err := d.ValidateSpec(s); err != nil {
		return DockerMutationResponse{}, err
	}
	in := struct {
		Request   HostExecutorRequest `json:"request"`
		Operation string              `json:"operation"`
	}{Request: HostExecutorRequest{RequestID: "req-" + s.ProjectName, IdempotencyKey: s.ProjectName + ":" + operation, Operation: "validate_deployment", ProjectName: s.ProjectName, DeploymentSlug: strings.TrimPrefix(s.ProjectName, TrustedProjectPrefix), AppImage: s.AppImage, WebImage: s.WebImage, RoutingNetwork: s.RoutingNetwork, DeploymentRoot: s.DeploymentRoot, DeploymentDir: s.DeploymentDir, ComposePath: s.ComposePath, StoragePath: filepath.Join(s.DeploymentDir, "storage"), BootstrapPath: filepath.Join(s.DeploymentDir, "bootstrap-cache"), MemoryMB: s.MemoryMB, CPUs: s.CPUs}, Operation: operation}
	body, err := json.Marshal(in)
	if err != nil {
		return DockerMutationResponse{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, d.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, "http://host-executor/v1/docker/execute", bytes.NewReader(body))
	if err != nil {
		return DockerMutationResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := d.client.Do(req)
	if err != nil {
		return DockerMutationResponse{}, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 128<<10+1))
	if err != nil || len(b) > 128<<10 {
		return DockerMutationResponse{}, fmt.Errorf("Host Executor response is unavailable")
	}
	var out DockerMutationResponse
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return out, fmt.Errorf("Host Executor rejected Docker operation: HTTP %d", res.StatusCode)
	}
	if out.State == "" || ((operation == "start_school_deployment" || operation == "inspect_school_deployment") && !out.Ready) {
		return out, fmt.Errorf("Docker operation did not reach the required lifecycle state")
	}
	return out, nil
}

func dockerPlanFromSpec(s DeploymentSpec) (DockerPlan, error) {
	if err := ValidateDeploymentSpec(s); err != nil {
		return DockerPlan{}, err
	}
	project := s.ProjectName
	slug := strings.TrimPrefix(project, TrustedProjectPrefix)
	private := s.PrivateNetwork
	volumes := []DockerVolume{{Name: project + "_storage", Persistent: true}, {Name: project + "_bootstrap", Persistent: false}}
	app := DockerContainer{Name: project + "-app", Service: "app", Image: s.AppImage, Networks: []string{private}, HealthCheck: DockerHealth{Command: s.AppHealthCheck, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 5}, Mounts: []DockerMount{{VolumeName: volumes[0].Name, Target: "/var/www/html/storage"}, {VolumeName: volumes[1].Name, Target: "/var/www/html/bootstrap-cache"}}}
	web := DockerContainer{Name: project + "-web", Service: "web", Image: s.WebImage, Networks: []string{private}, Aliases: []string{s.WebAlias}, HealthCheck: DockerHealth{Command: s.WebHealthCheck, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 5}}
	return DockerPlan{Version: 1, SchoolSlug: slug, ProjectName: project, ProjectPrefix: TrustedProjectPrefix, AppImage: s.AppImage, WebImage: s.WebImage, Network: DockerNetwork{PrivateNetwork: private, PrivateInternal: true, RoutingNetwork: s.RoutingNetwork, WebAlias: s.WebAlias}, App: app, Web: web, Volumes: volumes, Resources: DockerResources{MemoryMB: 512, CPUs: 1, PidsLimit: 128, MaxLogBytes: 1 << 20, OperationTimeoutSec: 120, ReadOnlyRootFS: true, NoNewPrivileges: true}, DeploymentDir: s.DeploymentDir, ComposePath: s.ComposePath}, nil
}
func canonicalDockerPlanHash(plan DockerPlan) (string, error) {
	b, err := json.Marshal(plan)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
func verifyExecutorSocketPath(path string) error {
	i, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("Host Executor socket unavailable: %w", err)
	}
	if i.Mode()&os.ModeSymlink != 0 || i.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("Host Executor endpoint is not a Unix socket")
	}
	return nil
}

var envKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

func readSchoolEnv(path string) ([]string, error) {
	i, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("school environment is unavailable: %w", err)
	}
	if i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("school environment permissions are unsafe")
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 128<<10 {
		return nil, fmt.Errorf("school environment cannot be read")
	}
	allowed := map[string]bool{"APP_KEY": true, "DB_DATABASE": true, "DB_USERNAME": true, "DB_PASSWORD": true}
	seen := map[string]bool{}
	var env []string
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !envKeyPattern.MatchString(key) || !allowed[key] || seen[key] || strings.ContainsAny(value, "\x00\r\n") {
			return nil, fmt.Errorf("school environment contains an invalid entry")
		}
		seen[key] = true
		env = append(env, key+"="+value)
	}
	for _, required := range []string{"APP_KEY", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
		found := false
		for _, item := range env {
			if strings.HasPrefix(item, required+"=") {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("school environment is missing %s", required)
		}
	}
	return env, nil
}
