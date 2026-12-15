package infra

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type helperTransport func(*http.Request) (*http.Response, error)

func (f helperTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCertificateHelperSignedRequest(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	client := &http.Client{Transport: helperTransport(func(r *http.Request) (*http.Response, error) {
		var a certificateRequest
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
			t.Fatal(err)
		}
		if a.Domain != "demo.educraft360.com" || a.SchoolSlug != "demo" || a.Operation != "issue_school_certificate" || a.KeyID != "test" {
			t.Fatalf("invalid scope: %+v", a)
		}
		if a.ExpiresAt.Before(time.Now()) || a.ExpiresAt.After(time.Now().Add(2*time.Minute)) {
			t.Fatal("invalid expiry")
		}
		payload := fmt.Sprintf("%d\n%s\n%s\n%s\n%s\n%d\n%s", a.Version, a.Operation, a.SchoolSlug, a.Domain, a.Nonce, a.ExpiresAt.Unix(), a.KeyID)
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		if a.Signature != hex.EncodeToString(mac.Sum(nil)) {
			t.Fatal("invalid signature")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"Domain":"demo.educraft360.com"}`)), Header: make(http.Header)}, nil
	})}
	c := CertificateHelper{Socket: "/run/test.sock", KeyID: "test", SigningKey: key, Client: client}
	if err := c.Ensure(context.Background(), "demo.educraft360.com"); err != nil {
		t.Fatal(err)
	}
}
func TestCertificateHelperRejectsUnsafeDomain(t *testing.T) {
	c := CertificateHelper{}
	for _, domain := range []string{"demo.evil.com", "a.b.educraft360.com", "-bad.educraft360.com", "demo.educraft360.com/../"} {
		if err := c.Ensure(context.Background(), domain); err == nil {
			t.Fatalf("accepted %q", domain)
		}
	}
}
