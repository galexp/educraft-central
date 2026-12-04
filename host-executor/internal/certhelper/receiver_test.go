package certhelper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeIssuer struct{ count int }

func (f *fakeIssuer) Ensure(_ context.Context, domain string) (Result, error) {
	f.count++
	return Result{Domain: domain}, nil
}
func TestReceiverSignedOneTimeIssuance(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "replay")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("s", 32))
	allowed := map[string]bool{"demo.educraft360.com": true}
	issuer := &fakeIssuer{}
	s := Receiver{SigningKey: key, AllowedDomains: allowed, Replay: ReplayStore{Directory: dir}, Issuer: issuer, Now: func() time.Time { return now }}
	a, err := SignAuthorization(Authorization{Version: 1, Operation: "issue_school_certificate", SchoolSlug: "demo", Domain: "demo.educraft360.com", Nonce: "some-long-random-nonce", ExpiresAt: now.Add(time.Minute), KeyID: "active"}, key, now, allowed)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(a)
	for i, want := range []int{http.StatusOK, http.StatusForbidden} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/certificates/issue", strings.NewReader(string(body))))
		if w.Code != want {
			t.Fatalf("request %d: got %d, want %d: %s", i, w.Code, want, w.Body.String())
		}
	}
	if issuer.count != 1 {
		t.Fatalf("issued %d times", issuer.count)
	}
}
func TestReceiverRejectsUnsignedRequest(t *testing.T) {
	now := time.Now().UTC()
	dir := filepath.Join(t.TempDir(), "replay")
	_ = os.Mkdir(dir, 0700)
	issuer := &fakeIssuer{}
	s := Receiver{SigningKey: []byte(strings.Repeat("s", 32)), AllowedDomains: map[string]bool{"demo.educraft360.com": true}, Replay: ReplayStore{Directory: dir}, Issuer: issuer, Now: func() time.Time { return now }}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/certificates/issue", strings.NewReader(`{"domain":"demo.educraft360.com"}`)))
	if w.Code != 403 || issuer.count != 0 {
		t.Fatalf("unexpected status %d count %d", w.Code, issuer.count)
	}
}
