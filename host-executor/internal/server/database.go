package server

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
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/config"
	"github.com/techknights/educraft360-central/host-executor/internal/dbhelper"
)

type databaseForwarder struct {
	socket, key, keyID string
	client             *http.Client
}
type databaseExecuteRequest struct {
	SchoolSlug     string `json:"school_slug"`
	IdempotencyKey string `json:"idempotency_key"`
	PlanHash       string `json:"plan_hash"`
}

func newDatabaseForwarder(c config.Config) (*databaseForwarder, error) {
	if len(c.AuthorizedProjects) == 0 || c.DBHelperSocket == "" || !filepath.IsAbs(c.DBHelperSocket) || filepath.Clean(c.DBHelperSocket) == "/run/mysql.sock" || filepath.Clean(c.DBHelperSocket) == "/var/run/mysqld/mysqld.sock" || c.DBSigningKey == "" || !safeDockerKeyID(c.DBSigningKeyID) {
		return nil, fmt.Errorf("complete private DB Helper authorization configuration is required")
	}
	i, err := os.Lstat(c.DBHelperSocket)
	if err != nil || i.Mode()&os.ModeSymlink != 0 || i.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("DB Helper endpoint is not a private Unix socket")
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", c.DBHelperSocket)
	}}
	return &databaseForwarder{socket: c.DBHelperSocket, key: c.DBSigningKey, keyID: c.DBSigningKeyID, client: &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (s *Server) databaseExecute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "", "method not allowed")
		return
	}
	if s.database == nil {
		writeError(w, http.StatusServiceUnavailable, "", "database provisioning is not configured")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	dec.DisallowUnknownFields()
	var in databaseExecuteRequest
	if err := dec.Decode(&in); err != nil {
		writeError(w, 400, "", "invalid database request")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeError(w, 400, "", "trailing JSON")
		return
	}
	if _, _, derr := dbhelper.DerivedIdentifiers(in.SchoolSlug); derr != nil || in.PlanHash == "" || !safeDockerKeyID(in.IdempotencyKey) || !s.Config.AuthorizedProjects["educraft-school-"+in.SchoolSlug] {
		writeError(w, 403, "", "database operation is not authorized")
		return
	}
	raw := dbhelper.Request{Version: 1, Nonce: nonceFor(in.IdempotencyKey), IdempotencyKey: in.IdempotencyKey, ExpiresAt: time.Now().UTC().Add(2 * time.Minute), AuthorizedOperation: "provision_school_database", SchoolSlug: in.SchoolSlug, DeploymentPlanHash: in.PlanHash, KeyID: s.database.keyID}
	raw.PlanHash = dbhelper.PlanHash(raw)
	raw, err := dbhelper.Sign(raw, []byte(s.database.key))
	if err != nil {
		writeError(w, 500, "", "database authorization failed")
		return
	}
	body, _ := json.Marshal(raw)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://db-helper/v1/database/provision", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := s.database.client.Do(req)
	if err != nil {
		writeError(w, 502, "", "DB Helper unavailable")
		return
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 64<<10+1))
	if err != nil || len(out) > 64<<10 {
		writeError(w, 502, "", "invalid DB Helper response")
		return
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		writeError(w, res.StatusCode, "", "DB Helper rejected operation")
		return
	}
	var got dbhelper.Response
	if json.Unmarshal(out, &got) != nil || !got.Valid || got.State != "completed" {
		writeError(w, 502, "", "database provisioning did not complete")
		return
	}
	writeJSON(w, 200, got)
}

func nonceFor(v string) string {
	h := sha256.Sum256([]byte("educraft360-host-executor/db/" + v))
	return "nonce-" + hex.EncodeToString(h[:16])
}
