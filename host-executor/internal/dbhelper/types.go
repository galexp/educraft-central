package dbhelper

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const signingDomain = "educraft360-db-helper/v1/operation"

type Config struct {
	SocketPath, AuditPath, StatePath, SigningKey, KeyID, ServiceUser string
	DSN                                                              string
	ApplyEnabled                                                     bool
	AllowedUIDs, AllowedGIDs                                         map[uint32]bool
	PeerPolicy                                                       string
	MaxConcurrent, MaxPerMinute                                      int
	CredentialHandoff                                                Handoff
}

type Request struct {
	Version             int       `json:"version"`
	Nonce               string    `json:"nonce"`
	IdempotencyKey      string    `json:"idempotency_key"`
	ExpiresAt           time.Time `json:"expires_at"`
	AuthorizedOperation string    `json:"authorized_operation"`
	PlanHash            string    `json:"plan_hash"`
	DeploymentPlanHash  string    `json:"deployment_plan_hash,omitempty"`
	SchoolSlug          string    `json:"school_slug"`
	Signature           string    `json:"signature"`
	KeyID               string    `json:"key_id"`
}

// Correct the combined field tags while keeping the schema explicit.
func (r Request) MarshalJSON() ([]byte, error) {
	type wire struct {
		Version             int       `json:"version"`
		Nonce               string    `json:"nonce"`
		IdempotencyKey      string    `json:"idempotency_key"`
		ExpiresAt           time.Time `json:"expires_at"`
		AuthorizedOperation string    `json:"authorized_operation"`
		PlanHash            string    `json:"plan_hash"`
		DeploymentPlanHash  string    `json:"deployment_plan_hash,omitempty"`
		SchoolSlug          string    `json:"school_slug"`
		Signature           string    `json:"signature"`
		KeyID               string    `json:"key_id"`
	}
	return json.Marshal(wire{Version: r.Version, Nonce: r.Nonce, IdempotencyKey: r.IdempotencyKey, ExpiresAt: r.ExpiresAt, AuthorizedOperation: r.AuthorizedOperation, PlanHash: r.PlanHash, DeploymentPlanHash: r.DeploymentPlanHash, SchoolSlug: r.SchoolSlug, Signature: r.Signature, KeyID: r.KeyID})
}
func (r *Request) UnmarshalJSON(b []byte) error {
	type wire struct {
		Version             int       `json:"version"`
		Nonce               string    `json:"nonce"`
		IdempotencyKey      string    `json:"idempotency_key"`
		ExpiresAt           time.Time `json:"expires_at"`
		AuthorizedOperation string    `json:"authorized_operation"`
		PlanHash            string    `json:"plan_hash"`
		DeploymentPlanHash  string    `json:"deployment_plan_hash,omitempty"`
		SchoolSlug          string    `json:"school_slug"`
		Signature           string    `json:"signature"`
		KeyID               string    `json:"key_id"`
	}
	var w wire
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*r = Request{Version: w.Version, Nonce: w.Nonce, IdempotencyKey: w.IdempotencyKey, ExpiresAt: w.ExpiresAt, AuthorizedOperation: w.AuthorizedOperation, PlanHash: w.PlanHash, DeploymentPlanHash: w.DeploymentPlanHash, SchoolSlug: w.SchoolSlug, Signature: w.Signature, KeyID: w.KeyID}
	return nil
}

type Response struct {
	RequestID     string `json:"request_id"`
	Valid         bool   `json:"valid"`
	State         string `json:"state"`
	DatabaseName  string `json:"database_name,omitempty"`
	Username      string `json:"username,omitempty"`
	CredentialRef string `json:"credential_ref,omitempty"`
	Error         string `json:"error,omitempty"`
}
type Credentials struct{ DatabaseName, Username, Password string }
type Handoff interface{ Deliver(Credentials) error }
type SchoolHandoff interface {
	DeliverSchool(string, Credentials) (string, error)
}

// FileHandoff stores only a school-scoped, permission-restricted database
// environment file. It is intentionally separate from the database password
// response: callers receive an opaque reference, never the secret.
type FileHandoff struct{ Root string }

func (h FileHandoff) Deliver(Credentials) error {
	return fmt.Errorf("school-bound credential handoff is required")
}
func (h FileHandoff) DeliverSchool(slug string, c Credentials) (string, error) {
	if !validSlug(slug) || h.Root == "" || !filepath.IsAbs(h.Root) {
		return "", fmt.Errorf("invalid credential handoff target")
	}
	root, err := filepath.EvalSymlinks(h.Root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, slug)
	if rel, _ := filepath.Rel(root, dir); rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("credential path escapes root")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	for _, p := range []string{dir, filepath.Join(dir, "database.env")} {
		i, e := os.Lstat(p)
		if e == nil {
			if i.Mode()&os.ModeSymlink != 0 || !i.IsDir() && p == dir || !i.Mode().IsRegular() && p != dir || i.Mode().Perm()&0077 != 0 {
				return "", fmt.Errorf("credential path is unsafe")
			}
			if st, ok := i.Sys().(*syscall.Stat_t); ok && st.Uid != uint32(os.Geteuid()) {
				return "", fmt.Errorf("credential ownership is unsafe")
			}
			if p != dir {
				return "", fmt.Errorf("credential already exists; recovery is required")
			}
		} else if !os.IsNotExist(e) {
			return "", e
		}
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return "", err
	}
	ref := "credref-" + slug + "-" + hex.EncodeToString(random[:])
	content := []byte("DB_DATABASE=" + c.DatabaseName + "\nDB_USERNAME=" + c.Username + "\nDB_PASSWORD=" + c.Password + "\n")
	tmp := filepath.Join(dir, ".database.env-"+hex.EncodeToString(random[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	if _, err = f.Write(content); err == nil {
		err = f.Sync()
	}
	if ce := f.Close(); err == nil {
		err = ce
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err = os.Rename(tmp, filepath.Join(dir, "database.env")); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	d, err := os.Open(dir)
	if err == nil {
		err = d.Sync()
		_ = d.Close()
	}
	if err != nil {
		return "", err
	}
	return ref, nil
}

func PlanHash(r Request) string {
	c := r
	c.Signature = ""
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
	if c.SigningKey == "" {
		return fmt.Errorf("signing key is not configured")
	}
	key := c.KeyID
	if key == "" {
		key = "active"
	}
	now := time.Now().UTC()
	if r.Version != 1 || r.KeyID != key || r.AuthorizedOperation != "provision_school_database" || r.ExpiresAt.IsZero() || now.After(r.ExpiresAt) || r.ExpiresAt.After(now.Add(15*time.Minute)) {
		return fmt.Errorf("invalid or expired operation envelope")
	}
	if r.PlanHash != PlanHash(r) {
		return fmt.Errorf("plan hash mismatch")
	}
	if r.DeploymentPlanHash == "" || len(r.DeploymentPlanHash) != 64 {
		return fmt.Errorf("deployment plan binding is required")
	}
	b, _ := signingBytes(r)
	m := hmac.New(sha256.New, []byte(c.SigningKey))
	_, _ = m.Write(b)
	want := hex.EncodeToString(m.Sum(nil))
	if !hmac.Equal([]byte(strings.ToLower(r.Signature)), []byte(want)) {
		return fmt.Errorf("invalid operation signature")
	}
	if !safe(r.Nonce) || !safe(r.IdempotencyKey) || !validSlug(r.SchoolSlug) {
		return fmt.Errorf("invalid school identity")
	}
	return nil
}
func signingBytes(r Request) ([]byte, error) {
	r.Signature = ""
	b, e := json.Marshal(r)
	return append([]byte(signingDomain+"\n"), b...), e
}
func safe(v string) bool {
	if len(v) < 1 || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}
func validSlug(v string) bool {
	if len(v) < 1 || len(v) > 24 {
		return false
	}
	for _, r := range v {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}
func DerivedIdentifiers(slug string) (string, string, error) {
	if !validSlug(slug) {
		return "", "", fmt.Errorf("invalid school slug")
	}
	return "educraft_school_" + slug, "ec_" + slug, nil
}
