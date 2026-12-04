package certhelper

import (
 "crypto/hmac"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "fmt"
 "strings"
 "time"
)

// Authorization is a narrowly scoped, signed request to a future privileged
// certificate helper. It carries no arbitrary shell commands or filesystem paths.
// The privileged receiver must additionally enforce replay protection and
// independently derive its domain allowlist from trusted deployment state.
type Authorization struct {
 Version int `json:"version"`
 Operation string `json:"operation"`
 SchoolSlug string `json:"school_slug"`
 Domain string `json:"domain"`
 Nonce string `json:"nonce"`
 ExpiresAt time.Time `json:"expires_at"`
 KeyID string `json:"key_id"`
 Signature string `json:"signature"`
}

func (a Authorization) payload() string {
 return fmt.Sprintf("%d\n%s\n%s\n%s\n%s\n%d\n%s", a.Version, a.Operation, a.SchoolSlug, a.Domain, a.Nonce, a.ExpiresAt.UTC().Unix(), a.KeyID)
}

func (a Authorization) validate(now time.Time, allowed map[string]bool) error {
 if a.Version != 1 || a.Operation != "issue_school_certificate" { return errors.New("unsupported certificate operation") }
 if len(a.SchoolSlug) < 1 || len(a.SchoolSlug) > 63 || a.SchoolSlug[0] == '-' || a.SchoolSlug[len(a.SchoolSlug)-1] == '-' { return errors.New("invalid school slug") }
 for _, r := range a.SchoolSlug { if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') { return errors.New("invalid school slug") } }
 if a.Domain != a.SchoolSlug+".educraft360.com" { return errors.New("school domain mismatch") }
 if err := ValidateDomain(a.Domain, allowed); err != nil { return err }
 if len(a.Nonce) < 16 || len(a.Nonce) > 128 || strings.ContainsAny(a.Nonce, "\r\n") { return errors.New("invalid nonce") }
 if len(a.KeyID) < 1 || len(a.KeyID) > 64 || strings.ContainsAny(a.KeyID, "\r\n") { return errors.New("invalid key ID") }
 if !a.ExpiresAt.After(now) || a.ExpiresAt.After(now.Add(2*time.Minute)) { return errors.New("certificate authorization expired or too long-lived") }
 return nil
}

// SignAuthorization signs an already-scoped request. A dedicated key of at
// least 32 bytes is required; do not reuse database or Docker signing keys.
func SignAuthorization(a Authorization, key []byte, now time.Time, allowed map[string]bool) (Authorization, error) {
 if len(key) < 32 { return Authorization{}, errors.New("certificate signing key too short") }
 if err := a.validate(now, allowed); err != nil { return Authorization{}, err }
 mac := hmac.New(sha256.New, key)
 _, _ = mac.Write([]byte(a.payload()))
 a.Signature = hex.EncodeToString(mac.Sum(nil))
 return a, nil
}

// VerifyAuthorization checks signature and scope, but is NOT sufficient on its
// own for execution: the receiver must atomically reject reused nonces.
func VerifyAuthorization(a Authorization, key []byte, now time.Time, allowed map[string]bool) error {
 if len(key) < 32 { return errors.New("certificate signing key too short") }
 if err := a.validate(now, allowed); err != nil { return err }
 sig, err := hex.DecodeString(a.Signature)
 if err != nil || len(sig) != sha256.Size { return errors.New("invalid certificate signature") }
 mac := hmac.New(sha256.New, key)
 _, _ = mac.Write([]byte(a.payload()))
 if !hmac.Equal(sig, mac.Sum(nil)) { return errors.New("invalid certificate signature") }
 return nil
}
