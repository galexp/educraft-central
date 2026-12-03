package dockerhelper

// engine.go is the only Docker socket owner. The service does not construct
// this executor by default; deployment must inject an independently verified
// rootless environment witness. The API surface is fixed and typed.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type EnvironmentVerifier interface{ Verify(context.Context) error }
type EngineMutationConfig struct {
	SocketPath       string
	ExpectedDaemonID string
	Timeout          time.Duration
	Environment      EnvironmentVerifier
}
type EngineMutationExecutor struct {
	cfg    EngineMutationConfig
	client *http.Client
}

func NewEngineMutationExecutor(c EngineMutationConfig) (*EngineMutationExecutor, error) {
	if c.Environment == nil || !filepath.IsAbs(c.SocketPath) || filepath.Clean(c.SocketPath) == "/run/docker.sock" || filepath.Clean(c.SocketPath) == "/var/run/docker.sock" || c.ExpectedDaemonID == "" || c.Timeout <= 0 || c.Timeout > 30*time.Second {
		return nil, fmt.Errorf("verified rootless Docker executor configuration is required")
	}
	if err := verifyEngineSocket(c.SocketPath); err != nil {
		return nil, err
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: c.Timeout}).DialContext(ctx, "unix", c.SocketPath)
	}}
	return &EngineMutationExecutor{cfg: c, client: &http.Client{Transport: tr, Timeout: c.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (e *EngineMutationExecutor) Execute(ctx context.Context, env DockerOperationEnvelope, result DockerValidationResult) (MutationExecutionResult, error) {
	if err := e.cfg.Environment.Verify(ctx); err != nil {
		return MutationExecutionResult{}, fmt.Errorf("rootless environment verification failed: %w", err)
	}
	if err := e.verifyDaemon(ctx); err != nil {
		return MutationExecutionResult{}, err
	}
	switch env.AuthorizedOperation {
	case MutationPrepareNetwork:
		if err := e.network(ctx, env.Plan, result.PlanHash); err != nil {
			return MutationExecutionResult{}, err
		}
		return MutationExecutionResult{State: "prepared"}, nil
	case MutationPrepareVolume:
		for _, v := range env.Plan.Volumes {
			if err := e.volume(ctx, env.Plan, v, result.PlanHash); err != nil {
				return MutationExecutionResult{}, err
			}
		}
		return MutationExecutionResult{State: "prepared"}, nil
	case MutationCreateApp:
		_, err := e.container(ctx, env.Plan, false, result.PlanHash)
		if err != nil {
			return MutationExecutionResult{}, err
		}
		return MutationExecutionResult{State: "created"}, nil
	case MutationCreateWeb:
		_, err := e.container(ctx, env.Plan, true, result.PlanHash)
		if err != nil {
			return MutationExecutionResult{}, err
		}
		return MutationExecutionResult{State: "created"}, nil
	case MutationStart, OperationStart:
		if err := e.start(ctx, env.Plan); err != nil {
			return MutationExecutionResult{}, err
		}
		return MutationExecutionResult{State: "ready", Ready: true}, nil
	case OperationHealth:
		if err := e.health(ctx, env.Plan); err != nil {
			return MutationExecutionResult{}, err
		}
		return MutationExecutionResult{State: "ready", Ready: true}, nil
	case MutationStop:
		if err := e.stop(ctx, env.Plan); err != nil {
			return MutationExecutionResult{}, err
		}
		return MutationExecutionResult{State: "stopped"}, nil
	case MutationRecover, OperationRollback:
		if err := e.stop(ctx, env.Plan); err != nil {
			return MutationExecutionResult{}, err
		}
		return MutationExecutionResult{State: "recovery_complete"}, nil
	default:
		return MutationExecutionResult{}, fmt.Errorf("Docker operation is not approved")
	}
}

type engineResponse struct {
	ID       string            `json:"Id"`
	Name     string            `json:"Name"`
	Labels   map[string]string `json:"Labels"`
	Internal bool              `json:"Internal"`
	Config   struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	State struct {
		Running bool `json:"Running"`
		Health  struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
}

func (e *EngineMutationExecutor) verifyDaemon(ctx context.Context) error {
	var v struct {
		ID string `json:"ID"`
	}
	if err := e.request(ctx, http.MethodGet, "/version", nil, &v); err != nil {
		return err
	}
	var i struct {
		SecurityOptions []string `json:"SecurityOptions"`
	}
	if err := e.request(ctx, http.MethodGet, "/info", nil, &i); err != nil {
		return err
	}
	rootless := false
	for _, x := range i.SecurityOptions {
		if strings.Contains(strings.ToLower(x), "rootless") {
			rootless = true
		}
	}
	if v.ID != e.cfg.ExpectedDaemonID || !rootless {
		return fmt.Errorf("Docker daemon identity or rootless mode mismatch")
	}
	return nil
}
func resourceLabels(p DockerDeploymentPlan, kind, name, hash string) map[string]string {
	return map[string]string{"educraft360.managed": "true", "educraft360.school_slug": p.SchoolSlug, "educraft360.project": p.ProjectName, "educraft360.resource_kind": kind, "educraft360.resource_name": name, "educraft360.plan_hash": hash}
}
func (e *EngineMutationExecutor) network(ctx context.Context, p DockerDeploymentPlan, hash string) error {
	var x engineResponse
	if err := e.request(ctx, http.MethodGet, "/networks/"+url.PathEscape(p.Network.PrivateNetwork), nil, &x); err == nil {
		expected := resourceLabels(p, "network", p.Network.PrivateNetwork, hash)
		if x.Name != p.Network.PrivateNetwork || !x.Internal || !labelsMatch(x.Labels, expected) {
			return fmt.Errorf("network ownership mismatch")
		}
		return nil
	} else if !notFound(err) {
		return err
	}
	return e.request(ctx, http.MethodPost, "/networks/create", map[string]any{"Name": p.Network.PrivateNetwork, "Driver": "bridge", "Internal": true, "CheckDuplicate": true, "Labels": resourceLabels(p, "network", p.Network.PrivateNetwork, hash)}, nil)
}
func (e *EngineMutationExecutor) volume(ctx context.Context, p DockerDeploymentPlan, v DockerVolumePolicy, hash string) error {
	expected := resourceLabels(p, "volume", v.Name, hash)
	var x engineResponse
	if err := e.request(ctx, http.MethodGet, "/volumes/"+url.PathEscape(v.Name), nil, &x); err == nil {
		if x.Name != v.Name || !labelsMatch(x.Labels, expected) {
			return fmt.Errorf("volume ownership mismatch")
		}
		return nil
	} else if !notFound(err) {
		return err
	}
	return e.request(ctx, http.MethodPost, "/volumes/create", map[string]any{"Name": v.Name, "Driver": "local", "Labels": expected}, nil)
}
func (e *EngineMutationExecutor) container(ctx context.Context, p DockerDeploymentPlan, web bool, hash string) (string, error) {
	c := p.App
	name := p.App.Name
	if web {
		c = p.Web
		name = p.Web.Name
	}
	var x engineResponse
	if err := e.request(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, &x); err == nil {
		expected := resourceLabels(p, "container", name, hash)
		if x.Name != "/"+name || x.Config.Image != c.Image || !labelsMatch(x.Config.Labels, expected) {
			return "", fmt.Errorf("container ownership mismatch")
		}
		return x.ID, nil
	} else if !notFound(err) {
		return "", err
	}
	mounts := []map[string]string{}
	for _, m := range c.Mounts {
		mounts = append(mounts, map[string]string{"Type": "volume", "Source": m.VolumeName, "Target": m.Target})
	}
	payload := map[string]any{"Image": c.Image, "Labels": resourceLabels(p, "container", name, hash), "HostConfig": map[string]any{"NetworkMode": p.Network.PrivateNetwork, "ReadonlyRootfs": true, "SecurityOpt": []string{"no-new-privileges:true"}, "Memory": int64(p.Resources.MemoryMB) * 1024 * 1024, "NanoCpus": int64(p.Resources.CPUs) * 1000000000, "PidsLimit": p.Resources.PidsLimit, "Mounts": mounts}, "NetworkingConfig": map[string]any{"EndpointsConfig": map[string]any{p.Network.PrivateNetwork: map[string]any{"Aliases": c.Aliases}}}, "Healthcheck": map[string]any{"Test": []string{"CMD-SHELL", c.HealthCheck.Command}, "Interval": int64(c.HealthCheck.IntervalSeconds) * int64(time.Second), "Timeout": int64(c.HealthCheck.TimeoutSeconds) * int64(time.Second), "Retries": c.HealthCheck.Retries}}
	var out engineResponse
	if err := e.request(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(name), payload, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", fmt.Errorf("Docker returned no container ID")
	}
	return out.ID, nil
}
func (e *EngineMutationExecutor) start(ctx context.Context, p DockerDeploymentPlan) error {
	for _, n := range []string{p.App.Name, p.Web.Name} {
		if err := e.request(ctx, http.MethodPost, "/containers/"+url.PathEscape(n)+"/start", nil, nil); err != nil {
			return err
		}
	}
	return nil
}
func (e *EngineMutationExecutor) health(ctx context.Context, p DockerDeploymentPlan) error {
	for _, n := range []string{p.App.Name, p.Web.Name} {
		var x engineResponse
		if err := e.request(ctx, http.MethodGet, "/containers/"+url.PathEscape(n)+"/json", nil, &x); err != nil {
			return err
		}
		if !x.State.Running || x.State.Health.Status != "healthy" {
			return fmt.Errorf("container %s is unhealthy", n)
		}
	}
	return nil
}
func (e *EngineMutationExecutor) stop(ctx context.Context, p DockerDeploymentPlan) error {
	for _, n := range []string{p.Web.Name, p.App.Name} {
		if err := e.request(ctx, http.MethodPost, "/containers/"+url.PathEscape(n)+"/stop?t=10", nil, nil); err != nil && !notFound(err) {
			return err
		}
	}
	return nil
}
func (e *EngineMutationExecutor) request(ctx context.Context, method, path string, payload, out any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil {
		return err
	}
	if len(b) > 1<<20 {
		return fmt.Errorf("Docker response too large")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return engineAPIError{Status: res.StatusCode, Body: string(b)}
	}
	if out != nil && len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return err
		}
	}
	return nil
}

type engineAPIError struct {
	Status int
	Body   string
}

func (e engineAPIError) Error() string { return fmt.Sprintf("Docker API HTTP %d", e.Status) }
func notFound(err error) bool {
	var e engineAPIError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}
func labelsMatch(actual, expected map[string]string) bool {
	for k, v := range expected {
		if actual == nil || actual[k] != v {
			return false
		}
	}
	return true
}
func verifyEngineSocket(path string) error {
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if i.Mode()&os.ModeSocket == 0 || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("unsafe Docker socket")
	}
	return nil
}
