package certhelper

import (
 "strings"
 "testing"
 "time"
)
func TestCertificateAuthorization(t *testing.T) {
 now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
 key := []byte(strings.Repeat("k", 32))
 allowed := map[string]bool{"demo.educraft360.com": true}
 a := Authorization{Version:1, Operation:"issue_school_certificate", SchoolSlug:"demo", Domain:"demo.educraft360.com", Nonce:"random-nonce-123456789", ExpiresAt:now.Add(time.Minute), KeyID:"active"}
 signed, err := SignAuthorization(a, key, now, allowed)
 if err != nil { t.Fatal(err) }
 if err := VerifyAuthorization(signed, key, now, allowed); err != nil { t.Fatal(err) }
 altered := signed; altered.Domain = "other.educraft360.com"
 if VerifyAuthorization(altered, key, now, allowed) == nil { t.Fatal("accepted altered domain") }
 altered = signed; altered.Nonce = "changed-nonce-123456"
 if VerifyAuthorization(altered, key, now, allowed) == nil { t.Fatal("accepted altered nonce") }
 if VerifyAuthorization(signed, key, now.Add(2*time.Minute), allowed) == nil { t.Fatal("accepted expired request") }
 if VerifyAuthorization(signed, []byte(strings.Repeat("x",32)), now, allowed) == nil { t.Fatal("accepted wrong key") }
 if _, err := SignAuthorization(a, key, now, map[string]bool{}); err == nil { t.Fatal("accepted unauthorized domain") }
}
