package dockerhelper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxDockerResponse    = 1 << 20
	defaultDockerTimeout = 5 * time.Second
)

// ReadOnlyDockerConfig identifies one isolated daemon. It deliberately has no
// TCP endpoint, Docker CLI setting or fallback/default context.
type ReadOnlyDockerConfig struct {
	SocketPath       string
	ExpectedDaemonID string
	RequestTimeout   time.Duration
	MaxResponseBytes int64
	Policy           Policy
}

type DockerDaemonIdentity struct {
	ID            string `json:"id"`
	ServerVersion string `json:"server_version"`
	APIVersion    string `json:"api_version"`
	Rootless      bool   `json:"rootless"`
}

type DockerContainerInspection struct {
	ID          string                             `json:"id"`
	Name        string                             `json:"name"`
	Image       string                             `json:"image"`
	ImageDigest string                             `json:"image_digest"`
	Labels      map[string]string                  `json:"labels"`
	Networks    map[string]DockerNetworkAttachment `json:"networks"`
}

type DockerNetworkAttachment struct {
	Aliases []string `json:"aliases"`
}

type DockerNetworkInspection struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Internal bool              `json:"internal"`
	Labels   map[string]string `json:"labels"`
}

type DockerVolumeInspection struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Labels     map[string]string `json:"labels"`
	Persistent bool              `json:"persistent"`
}

type DockerDeploymentInspection struct {
	Daemon  DockerDaemonIdentity
	App     DockerContainerInspection
	Web     DockerContainerInspection
	Network DockerNetworkInspection
	Volumes []DockerVolumeInspection
}

type ReadOnlyDockerClient interface {
	VerifyDaemon(context.Context) (DockerDaemonIdentity, error)
	InspectContainer(context.Context, string) (DockerContainerInspection, error)
	InspectNetwork(context.Context, string) (DockerNetworkInspection, error)
	InspectVolume(context.Context, string) (DockerVolumeInspection, error)
	InspectDeployment(context.Context, DockerDeploymentPlan, string) (DockerDeploymentInspection, error)
}

type readOnlyDockerClient struct {
	cfg      ReadOnlyDockerConfig
	http     *http.Client
	mu       sync.Mutex
	identity DockerDaemonIdentity
	verified bool
}

func NewReadOnlyDockerClient(cfg ReadOnlyDockerConfig) (ReadOnlyDockerClient, error) {
	if err := validateReadOnlyDockerConfig(cfg); err != nil {
		return nil, err
	}
	if err := verifyDockerSocket(cfg.SocketPath); err != nil {
		return nil, err
	}
	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = defaultDockerTimeout
	}
	max := cfg.MaxResponseBytes
	if max <= 0 {
		max = maxDockerResponse
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", cfg.SocketPath)
	}}
	return &readOnlyDockerClient{cfg: cfg, http: &http.Client{Transport: tr, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// VerifyReadOnlyDaemonIdentity is the narrowly scoped identity probe used by
// the disposable Level 2 harness. It permits only /_ping, /version and /info;
// it does not expose a generic Docker request path or a mutation operation.
func VerifyReadOnlyDaemonIdentity(ctx context.Context, cfg ReadOnlyDockerConfig) (DockerDaemonIdentity, error) {
	if cfg.SocketPath == "" || !filepath.IsAbs(cfg.SocketPath) || cfg.ExpectedDaemonID == "" || !safeMeta(cfg.ExpectedDaemonID) {
		return DockerDaemonIdentity{}, fmt.Errorf("explicit daemon identity probe configuration is required")
	}
	if cfg.RequestTimeout < 0 || cfg.RequestTimeout > 30*time.Second {
		return DockerDaemonIdentity{}, fmt.Errorf("invalid Docker request timeout")
	}
	if err := verifyDockerSocket(cfg.SocketPath); err != nil {
		return DockerDaemonIdentity{}, err
	}
	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = defaultDockerTimeout
	}
	tr := &http.Transport{DisableKeepAlives: true, Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", cfg.SocketPath)
	}}
	c := &readOnlyDockerClient{cfg: cfg, http: &http.Client{Transport: tr, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return c.VerifyDaemon(ctx)
}

func validateReadOnlyDockerConfig(c ReadOnlyDockerConfig) error {
	if c.SocketPath == "" || !filepath.IsAbs(c.SocketPath) {
		return fmt.Errorf("absolute Docker Unix socket is required")
	}
	clean := filepath.Clean(c.SocketPath)
	if clean == "/var/run/docker.sock" || clean == "/run/docker.sock" {
		return fmt.Errorf("production Docker socket is prohibited")
	}
	if c.ExpectedDaemonID == "" || !safeMeta(c.ExpectedDaemonID) {
		return fmt.Errorf("expected daemon identity is required")
	}
	if err := ValidatePolicy(c.Policy); err != nil {
		return fmt.Errorf("Docker policy: %w", err)
	}
	if c.RequestTimeout < 0 || c.RequestTimeout > 30*time.Second {
		return fmt.Errorf("invalid Docker request timeout")
	}
	if c.MaxResponseBytes < 0 || c.MaxResponseBytes > 16<<20 {
		return fmt.Errorf("invalid Docker response limit")
	}
	return nil
}

func verifyDockerSocket(path string) error {
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		info, err := os.Lstat(parent)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("Docker socket parent path is unsafe")
		}
		if parent == filepath.Dir(path) && info.Mode().Perm()&0022 != 0 {
			return fmt.Errorf("Docker socket parent permissions are unsafe")
		}
		next := filepath.Dir(parent)
		if next == parent {
			break
		}
	}
	i, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("Docker socket unavailable: %w", err)
	}
	if i.Mode()&os.ModeSymlink != 0 || i.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("Docker endpoint is not a Unix socket")
	}
	if i.Mode().Perm()&0007 != 0 {
		return fmt.Errorf("Docker socket permissions are unsafe")
	}
	if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("Docker socket ownership is unsafe")
	}
	return nil
}

func (c *readOnlyDockerClient) VerifyDaemon(ctx context.Context) (DockerDaemonIdentity, error) {
	pong, err := c.get(ctx, "/_ping")
	if err != nil {
		return DockerDaemonIdentity{}, err
	}
	if string(pong) != "OK" {
		return DockerDaemonIdentity{}, fmt.Errorf("unexpected Docker ping response")
	}
	var version struct {
		Version    string `json:"Version"`
		APIVersion string `json:"ApiVersion"`
	}
	if err = c.decode(ctx, "/version", &version); err != nil {
		return DockerDaemonIdentity{}, err
	}
	var info struct {
		ID              string   `json:"ID"`
		SecurityOptions []string `json:"SecurityOptions"`
	}
	if err = c.decode(ctx, "/info", &info); err != nil {
		return DockerDaemonIdentity{}, err
	}
	if info.ID == "" || info.ID != c.cfg.ExpectedDaemonID {
		return DockerDaemonIdentity{}, fmt.Errorf("Docker daemon identity mismatch")
	}
	identity := DockerDaemonIdentity{ID: info.ID, ServerVersion: version.Version, APIVersion: version.APIVersion, Rootless: hasRootless(info.SecurityOptions)}
	c.mu.Lock()
	c.identity, c.verified = identity, true
	c.mu.Unlock()
	return identity, nil
}

func hasRootless(options []string) bool {
	for _, option := range options {
		if strings.EqualFold(option, "rootless") || strings.HasPrefix(strings.ToLower(option), "rootless") {
			return true
		}
	}
	return false
}
func (c *readOnlyDockerClient) ensureVerified(ctx context.Context) error {
	_, err := c.VerifyDaemon(ctx)
	return err
}

func (c *readOnlyDockerClient) InspectContainer(ctx context.Context, name string) (DockerContainerInspection, error) {
	if err := c.ensureVerified(ctx); err != nil {
		return DockerContainerInspection{}, err
	}
	if !safeResourceName(name) {
		return DockerContainerInspection{}, fmt.Errorf("unsafe Docker resource name")
	}
	var out DockerContainerInspection
	err := c.decode(ctx, "/containers/"+url.PathEscape(name)+"/json", &out)
	if err == nil && (out.ID == "" || out.Name == "") {
		err = fmt.Errorf("incomplete Docker container response")
	}
	return out, err
}
func (c *readOnlyDockerClient) InspectNetwork(ctx context.Context, name string) (DockerNetworkInspection, error) {
	if err := c.ensureVerified(ctx); err != nil {
		return DockerNetworkInspection{}, err
	}
	if !safeResourceName(name) {
		return DockerNetworkInspection{}, fmt.Errorf("unsafe Docker resource name")
	}
	var out DockerNetworkInspection
	err := c.decode(ctx, "/networks/"+url.PathEscape(name), &out)
	if err == nil && (out.ID == "" || out.Name == "") {
		err = fmt.Errorf("incomplete Docker network response")
	}
	return out, err
}
func (c *readOnlyDockerClient) InspectVolume(ctx context.Context, name string) (DockerVolumeInspection, error) {
	if err := c.ensureVerified(ctx); err != nil {
		return DockerVolumeInspection{}, err
	}
	if !safeResourceName(name) {
		return DockerVolumeInspection{}, fmt.Errorf("unsafe Docker resource name")
	}
	var out DockerVolumeInspection
	err := c.decode(ctx, "/volumes/"+url.PathEscape(name), &out)
	if err == nil && (out.ID == "" || out.Name == "") {
		err = fmt.Errorf("incomplete Docker volume response")
	}
	return out, err
}
func (c *readOnlyDockerClient) InspectDeployment(ctx context.Context, plan DockerDeploymentPlan, nonce string) (DockerDeploymentInspection, error) {
	result, err := ValidatePlan(plan, c.cfg.Policy)
	if err != nil {
		return DockerDeploymentInspection{}, err
	}
	identity, err := c.VerifyDaemon(ctx)
	if err != nil {
		return DockerDeploymentInspection{}, err
	}
	app, err := c.InspectContainer(ctx, plan.App.Name)
	if err != nil {
		return DockerDeploymentInspection{}, err
	}
	web, err := c.InspectContainer(ctx, plan.Web.Name)
	if err != nil {
		return DockerDeploymentInspection{}, err
	}
	network, err := c.InspectNetwork(ctx, plan.Network.PrivateNetwork)
	if err != nil {
		return DockerDeploymentInspection{}, err
	}
	volumes := make([]DockerVolumeInspection, 0, len(plan.Volumes))
	for _, volume := range plan.Volumes {
		v, e := c.InspectVolume(ctx, volume.Name)
		if e != nil {
			return DockerDeploymentInspection{}, e
		}
		volumes = append(volumes, v)
	}
	if err = ValidateContainerInspection(plan, app, "app", nonce); err != nil {
		return DockerDeploymentInspection{}, err
	}
	if err = ValidateContainerInspection(plan, web, "web", nonce); err != nil {
		return DockerDeploymentInspection{}, err
	}
	if err = ValidateNetworkInspection(plan, network, nonce); err != nil {
		return DockerDeploymentInspection{}, err
	}
	for i, v := range volumes {
		if err = ValidateVolumeInspection(plan, v, i, nonce); err != nil {
			return DockerDeploymentInspection{}, err
		}
	}
	_ = result
	return DockerDeploymentInspection{Daemon: identity, App: app, Web: web, Network: network, Volumes: volumes}, nil
}

func (c *readOnlyDockerClient) get(ctx context.Context, path string) ([]byte, error) {
	r, err := c.request(ctx, path)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, c.maxResponse()+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > c.maxResponse() {
		return nil, fmt.Errorf("Docker response too large")
	}
	return b, nil
}
func (c *readOnlyDockerClient) decode(ctx context.Context, path string, out any) error {
	b, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	if int64(len(b)) > c.maxResponse() {
		return fmt.Errorf("Docker response too large")
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	if err = dec.Decode(out); err != nil {
		return fmt.Errorf("invalid Docker response")
	}
	var extra any
	if err = dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing Docker response")
	}
	return nil
}
func (c *readOnlyDockerClient) request(ctx context.Context, path string) (*http.Response, error) {
	if path == "" || !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("invalid Docker path")
	}
	if err := verifyDockerSocket(c.cfg.SocketPath); err != nil {
		return nil, err
	}
	timeout := c.cfg.RequestTimeout
	if timeout <= 0 {
		timeout = defaultDockerTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, "http://docker-helper"+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("Docker inspection returned HTTP %d", res.StatusCode)
	}
	return res, nil
}
func (c *readOnlyDockerClient) maxResponse() int64 {
	if c.cfg.MaxResponseBytes > 0 {
		return c.cfg.MaxResponseBytes
	}
	return maxDockerResponse
}

func ValidateContainerInspection(plan DockerDeploymentPlan, got DockerContainerInspection, service, nonce string) error {
	name, image, networks, aliases := plan.App.Name, plan.AppImage, []string{plan.Network.PrivateNetwork}, []string(nil)
	if service == "web" {
		name, image, aliases = plan.Web.Name, plan.WebImage, []string{plan.Network.WebAlias}
	}
	if got.ImageDigest != image {
		return fmt.Errorf("container content digest mismatch")
	}
	if got.ID == "" || got.Name != name || got.Image != image {
		return fmt.Errorf("container identity or image mismatch")
	}
	if err := validateOwnershipLabels(got.Labels, plan, nonce); err != nil {
		return err
	}
	if len(got.Networks) != len(networks) {
		return fmt.Errorf("container network membership mismatch")
	}
	for network := range got.Networks {
		found := false
		for _, expected := range networks {
			if network == expected {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("unexpected container network")
		}
		attachment := got.Networks[network]
		expectedAliases := []string(nil)
		if service == "web" && network == plan.Network.PrivateNetwork {
			expectedAliases = []string{plan.Network.WebAlias}
		}
		if !sameStrings(attachment.Aliases, expectedAliases) {
			return fmt.Errorf("container network aliases mismatch")
		}
	}
	if service == "web" {
		attachment, ok := got.Networks[plan.Network.PrivateNetwork]
		if !ok {
			return fmt.Errorf("web private network missing")
		}
		_ = attachment
		if _, ok := got.Networks[plan.Network.RoutingNetwork]; ok {
			return fmt.Errorf("routing bridge membership is forbidden")
		}
		_ = aliases
	}
	return nil
}

func safeResourceName(v string) bool {
	if len(v) == 0 || len(v) > 128 || strings.ContainsAny(v, "/\\?#%") {
		return false
	}
	for _, r := range v {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}
func ValidateNetworkInspection(plan DockerDeploymentPlan, got DockerNetworkInspection, nonce string) error {
	if got.ID == "" || got.Name != plan.Network.PrivateNetwork || !got.Internal {
		return fmt.Errorf("private network identity mismatch")
	}
	return validateOwnershipLabels(got.Labels, plan, nonce)
}
func ValidateVolumeInspection(plan DockerDeploymentPlan, got DockerVolumeInspection, index int, nonce string) error {
	if index < 0 || index >= len(plan.Volumes) {
		return fmt.Errorf("volume index invalid")
	}
	expected := plan.Volumes[index]
	if got.ID == "" || got.Name != expected.Name || got.Persistent != expected.Persistent {
		return fmt.Errorf("volume identity or persistence mismatch")
	}
	return validateOwnershipLabels(got.Labels, plan, nonce)
}
func validateOwnershipLabels(labels map[string]string, plan DockerDeploymentPlan, nonce string) error {
	if labels["educraft360.managed"] != "true" || labels["educraft360.school_slug"] != plan.SchoolSlug || labels["educraft360.project"] != plan.ProjectName || labels["educraft360.plan_hash"] == "" || labels["educraft360.plan_hash"] != mustPlanHash(plan) || labels["educraft360.operation_nonce"] != nonce {
		return fmt.Errorf("resource ownership labels mismatch")
	}
	return nil
}
func mustPlanHash(plan DockerDeploymentPlan) string { h, _ := CanonicalPlanHash(plan); return h }

// ID is intentionally a method so callers cannot mistake a missing Docker ID
// for a valid resource. It is populated from the common inspection payload.
