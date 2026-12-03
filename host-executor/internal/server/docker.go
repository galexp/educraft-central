package server

// This file is the only Host Executor -> Docker Helper forwarding boundary.
// The Provisioner is never given the helper signing key or a Docker socket.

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
	"strings"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/config"
	"github.com/techknights/educraft360-central/host-executor/internal/dockerhelper"
	"github.com/techknights/educraft360-central/host-executor/internal/executor"
)

type dockerForwarder struct {
	socket, key, keyID string
	client             *http.Client
}

type dockerExecuteRequest struct {
	Request   executor.DeploymentRequest `json:"request"`
	Operation string                     `json:"operation"`
}

func newDockerForwarder(c config.Config) (*dockerForwarder, error) {
	if len(c.AuthorizedProjects) == 0 || c.DockerHelperSocket == "" || !filepath.IsAbs(c.DockerHelperSocket) || filepath.Clean(c.DockerHelperSocket) == "/run/docker.sock" || filepath.Clean(c.DockerHelperSocket) == "/var/run/docker.sock" || c.DockerSigningKey == "" || !safeDockerKeyID(c.DockerSigningKeyID) {
		return nil, fmt.Errorf("complete private Docker Helper authorization configuration is required")
	}
	if i, err := os.Lstat(c.DockerHelperSocket); err != nil || i.Mode()&os.ModeSymlink != 0 || i.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("Docker Helper endpoint is not a private Unix socket")
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", c.DockerHelperSocket)
	}}
	return &dockerForwarder{socket: c.DockerHelperSocket, key: c.DockerSigningKey, keyID: c.DockerSigningKeyID, client: &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (s *Server) dockerExecute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "", "method not allowed")
		return
	}
	if s.docker == nil {
		writeError(w, http.StatusServiceUnavailable, "", "Docker execution is not configured")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 96<<10))
	dec.DisallowUnknownFields()
	var in dockerExecuteRequest
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "", "invalid Docker execution request")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, in.Request.RequestID, "trailing JSON")
		return
	}
	if !allowedDockerOperation(in.Operation) || in.Request.Operation != "validate_deployment" {
		writeError(w, http.StatusBadRequest, in.Request.RequestID, "Docker operation is not authorized")
		return
	}
	if !s.Config.AuthorizedProjects[in.Request.ProjectName] {
		writeError(w, http.StatusForbidden, in.Request.RequestID, "school deployment is not authorized")
		return
	}
	plan, err := s.Executor.Validate(in.Request)
	if err != nil {
		writeError(w, http.StatusBadRequest, in.Request.RequestID, err.Error())
		return
	}
	dp, err := dockerhelper.PlanFromInput(dockerhelper.PlanInput{SchoolSlug: in.Request.DeploymentSlug, ProjectName: plan.ProjectName, ProjectPrefix: executor.ProjectPrefix, AppImage: plan.AppImage, WebImage: plan.WebImage, PrivateNetwork: plan.PrivateNetwork, RoutingNetwork: plan.RoutingNetwork, WebAlias: plan.WebAlias, DeploymentDir: plan.DeploymentDir, ComposePath: plan.ComposePath, MemoryMB: plan.MemoryMB, CPUs: plan.CPUs, PidsLimit: 128})
	if err != nil {
		writeError(w, http.StatusBadRequest, in.Request.RequestID, "Docker plan construction failed")
		return
	}
	hash, err := dockerhelper.CanonicalPlanHash(dp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, in.Request.RequestID, "Docker plan hashing failed")
		return
	}
	digest := sha256.Sum256([]byte(in.Request.IdempotencyKey + ":" + in.Operation))
	env := dockerhelper.DockerOperationEnvelope{Version: 1, Nonce: "nonce-" + hex.EncodeToString(digest[:16]), IdempotencyKey: in.Request.IdempotencyKey + ":" + in.Operation, ExpiresAt: time.Now().UTC().Add(2 * time.Minute), AuthorizedOperation: in.Operation, PlanHash: hash, Plan: dp, KeyID: s.docker.keyID}
	env, err = dockerhelper.SignEnvelope(env, []byte(s.docker.key))
	if err != nil {
		writeError(w, http.StatusInternalServerError, in.Request.RequestID, "Docker authorization failed")
		return
	}
	path := "/v1/docker/mutate"
	if in.Operation == dockerhelper.OperationHealth {
		path = "/v1/docker/inspect"
	} else if in.Operation == dockerhelper.MutationRecover {
		path = "/v1/docker/recover"
	}
	body, _ := json.Marshal(env)
	callCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(callCtx, http.MethodPost, "http://docker-helper"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := s.docker.client.Do(req)
	if err != nil {
		_ = s.Executor.RecordExecution(in.Request.IdempotencyKey, executor.StateRecovered, "Docker Helper forwarding failed; recovery required")
		writeError(w, http.StatusBadGateway, in.Request.RequestID, "Docker Helper unavailable")
		return
	}
	defer res.Body.Close()
	response, readErr := io.ReadAll(io.LimitReader(res.Body, 128<<10+1))
	if readErr != nil || len(response) > 128<<10 {
		_ = s.Executor.RecordExecution(in.Request.IdempotencyKey, executor.StateRecovered, "Docker Helper response unavailable; recovery required")
		writeError(w, http.StatusBadGateway, in.Request.RequestID, "Docker Helper response unavailable")
		return
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_ = s.Executor.RecordExecution(in.Request.IdempotencyKey, executor.StateRecovered, "Docker Helper rejected operation; recovery required")
		writeError(w, res.StatusCode, in.Request.RequestID, "Docker Helper rejected operation")
		return
	}
	var out dockerhelper.MutationExecutionResult
	dec = json.NewDecoder(bytes.NewReader(response))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil || out.State == "" {
		_ = s.Executor.RecordExecution(in.Request.IdempotencyKey, executor.StateRecovered, "invalid Docker Helper result; recovery required")
		writeError(w, http.StatusBadGateway, in.Request.RequestID, "invalid Docker Helper result")
		return
	}
	state := executor.StateCompleted
	if !out.Ready && in.Operation != dockerhelper.OperationHealth {
		state = executor.StateValidated
	}
	if err := s.Executor.RecordExecution(in.Request.IdempotencyKey, state, out.State); err != nil {
		writeError(w, http.StatusServiceUnavailable, in.Request.RequestID, "operation state persistence failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request_id": in.Request.RequestID, "state": out.State, "ready": out.Ready, "dry_run": false})
}

func allowedDockerOperation(op string) bool {
	switch op {
	case dockerhelper.MutationPrepareNetwork, dockerhelper.MutationPrepareVolume, dockerhelper.MutationCreateApp, dockerhelper.MutationCreateWeb, dockerhelper.MutationStart, dockerhelper.OperationHealth, dockerhelper.MutationStop, dockerhelper.MutationRecover:
		return true
	default:
		return false
	}
}

func safeDockerKeyID(v string) bool {
	if len(v) < 1 || len(v) > 64 || strings.TrimSpace(v) != v {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
