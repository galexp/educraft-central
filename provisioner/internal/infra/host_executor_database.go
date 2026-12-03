package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"time"
)

// HostExecutorDatabase requests database provisioning through the trusted
// Host Executor boundary. It deliberately cannot return a password.
type HostExecutorDatabase struct {
	SocketPath string
	Timeout    time.Duration
	client     *http.Client
}

func NewHostExecutorDatabase(socket string, timeout time.Duration) (*HostExecutorDatabase, error) {
	if !filepath.IsAbs(socket) || timeout <= 0 || timeout > 30*time.Second {
		return nil, fmt.Errorf("Host Executor socket and timeout are required")
	}
	if err := validateExecutorSocket(socket); err != nil {
		return nil, err
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socket)
	}}
	return &HostExecutorDatabase{SocketPath: socket, Timeout: timeout, client: &http.Client{Transport: tr, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (d *HostExecutorDatabase) PrepareDatabase(context.Context, string, string) (string, error) {
	return "", fmt.Errorf("plaintext database credentials are not available")
}
func (d *HostExecutorDatabase) PrepareDatabaseReference(ctx context.Context, schoolID, deploymentID, dbName, user, planHash string) (CredentialResult, error) {
	if d == nil || d.client == nil || schoolID == "" || deploymentID == "" || dbName == "" || user == "" || len(planHash) != 64 {
		return CredentialResult{}, fmt.Errorf("database credential request is incomplete")
	}
	payload, _ := json.Marshal(struct {
		SchoolSlug     string `json:"school_slug"`
		IdempotencyKey string `json:"idempotency_key"`
		PlanHash       string `json:"plan_hash"`
	}{schoolID, "db:" + deploymentID, planHash})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://host-executor/v1/database/execute", bytes.NewReader(payload))
	if err != nil {
		return CredentialResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := d.client.Do(req)
	if err != nil {
		return CredentialResult{}, err
	}
	defer res.Body.Close()
	var out struct {
		Valid         bool   `json:"valid"`
		State         string `json:"state"`
		DatabaseName  string `json:"database_name"`
		Username      string `json:"username"`
		CredentialRef string `json:"credential_ref"`
		Error         string `json:"error"`
	}
	if err = json.NewDecoder(res.Body).Decode(&out); err != nil {
		return CredentialResult{}, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 || !out.Valid || out.CredentialRef == "" || out.DatabaseName != dbName || out.Username != user {
		return CredentialResult{}, fmt.Errorf("database credential provisioning rejected")
	}
	return CredentialResult{SchoolID: schoolID, DeploymentID: deploymentID, DatabaseName: out.DatabaseName, Username: out.Username, CredentialRef: out.CredentialRef, State: out.State}, nil
}

var _ Database = (*HostExecutorDatabase)(nil)
var _ CredentialDatabase = (*HostExecutorDatabase)(nil)
