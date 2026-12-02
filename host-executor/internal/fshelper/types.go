package fshelper

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const ProjectPrefix = "educraft-school-"
const signingDomain = "educraft360-fs-helper/v1/operation"

type Config struct {
	SocketPath, Root, AuditPath, StatePath, SigningKey, KeyID, ServiceUser string
	AllowedUIDs, AllowedGIDs                                               map[uint32]bool
	PeerPolicy                                                             string
	MaxConcurrent                                                          int
	MaxPerMinute                                                           int
}
type Request struct {
	Version             int       `json:"version"`
	Nonce               string    `json:"nonce"`
	IdempotencyKey      string    `json:"idempotency_key"`
	ExpiresAt           time.Time `json:"expires_at"`
	AuthorizedOperation string    `json:"authorized_operation"`
	PlanHash            string    `json:"plan_hash"`
	ProjectName         string    `json:"project_name"`
	DeploymentSlug      string    `json:"deployment_slug"`
	FileName            string    `json:"file_name,omitempty"`
	Content             string    `json:"content,omitempty"`
	Signature           string    `json:"signature"`
	KeyID               string    `json:"key_id"`
}
type Response struct {
	RequestID     string `json:"request_id"`
	Valid         bool   `json:"valid"`
	DryRun        bool   `json:"dry_run"`
	State         string `json:"state"`
	DeploymentDir string `json:"deployment_dir,omitempty"`
	Error         string `json:"error,omitempty"`
}

// PlanHash is the SHA-256 of the canonical JSON request with the signature
// and embedded plan_hash fields cleared. Both the signer and verifier use
// this exact representation, including across JSON transport.
func PlanHash(r Request) string {
	c := r
	c.Signature = ""
	// The hash authenticates the request fields, not itself. Excluding the
	// embedded hash makes the canonical value stable before and after signing
	// and across JSON transport.
	c.PlanHash = ""
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func Sign(r Request, key []byte) (Request, error) {
	r.Signature = ""
	b, e := signingBytes(r)
	if e != nil {
		return r, e
	}
	m := hmac.New(sha256.New, key)
	_, _ = m.Write(b)
	r.Signature = hex.EncodeToString(m.Sum(nil))
	return r, nil
}
func Verify(r Request, c Config) error {
	if len(c.SigningKey) == 0 {
		return fmt.Errorf("signing key is not configured")
	}
	keyID := c.KeyID
	if keyID == "" {
		keyID = "active"
	}
	now := time.Now().UTC()
	if r.Version != 1 || r.KeyID != keyID || (r.AuthorizedOperation != "prepare_school_directory" && r.AuthorizedOperation != "write_managed_file" && r.AuthorizedOperation != "rollback_school_directory") || r.ExpiresAt.IsZero() || now.After(r.ExpiresAt) || r.ExpiresAt.After(now.Add(15*time.Minute)) {
		return fmt.Errorf("invalid or expired operation envelope")
	}
	if r.PlanHash != PlanHash(r) {
		return fmt.Errorf("plan hash mismatch")
	}
	b, _ := signingBytes(r)
	m := hmac.New(sha256.New, []byte(c.SigningKey))
	_, _ = m.Write(b)
	want := hex.EncodeToString(m.Sum(nil))
	if !hmac.Equal([]byte(strings.ToLower(r.Signature)), []byte(want)) {
		return fmt.Errorf("invalid operation signature")
	}
	if !safe(r.Nonce) || !safe(r.IdempotencyKey) || !safe(r.ProjectName) || !safe(r.DeploymentSlug) || r.ProjectName != ProjectPrefix+r.DeploymentSlug {
		return fmt.Errorf("invalid operation identity")
	}
	if r.AuthorizedOperation == "write_managed_file" && (r.FileName != ".env" && r.FileName != "compose.yml") {
		return fmt.Errorf("managed file is not approved")
	}
	return nil
}
func signingBytes(r Request) ([]byte, error) {
	r.Signature = ""
	b, e := json.Marshal(r)
	if e != nil {
		return nil, e
	}
	return append([]byte(signingDomain+"\n"), b...), nil
}
func safe(v string) bool {
	if len(v) < 1 || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}
