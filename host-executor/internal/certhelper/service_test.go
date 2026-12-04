package certhelper

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateDomain(t *testing.T) {
	allowed := map[string]bool{"school.educraft360.com": true}
	for _, tc := range []struct {
		domain string
		valid  bool
	}{
		{"school.educraft360.com", true},
		{"other.educraft360.com", false},
		{"SCHOOL.educraft360.com", false},
		{"school.educraft360.com.", false},
		{"*.educraft360.com", false},
		{"school..educraft360.com", false},
		{"school/../../etc", false},
		{strings.Repeat("a", 64) + ".educraft360.com", false},
	} {
		err := ValidateDomain(tc.domain, allowed)
		if (err == nil) != tc.valid {
			t.Errorf("domain %q: error=%v, expected valid=%v", tc.domain, err, tc.valid)
		}
	}
}

func TestEnsureFailsClosedWithoutExecutingDocker(t *testing.T) {
	domain := "school.educraft360.com"
	allowed := map[string]bool{domain: true}
	tmp := t.TempDir()
	certRoot := filepath.Join(tmp, "cert-staging")
	challengeRoot := filepath.Join(tmp, "challenge")
	for _, p := range []string{certRoot, challengeRoot} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	base := Config{CertbotImage: "certbot/certbot:v5.10.0", CertRoot: certRoot, ChallengeRoot: challengeRoot, AllowedDomains: allowed}
	if _, err := (Service{Config: base}).Ensure(context.Background(), domain); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("production must fail closed: %v", err)
	}
	base.Staging = true
	base.CertRoot = challengeRoot
	if _, err := (Service{Config: base}).Ensure(context.Background(), domain); err == nil {
		t.Fatal("shared mount roots must be rejected")
	}
	base.CertRoot = filepath.Join(tmp, "cert-prod")
	if err := os.Mkdir(base.CertRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := (Service{Config: base}).Ensure(context.Background(), domain); err == nil || !strings.Contains(err.Error(), "dedicated staging") {
		t.Fatalf("non-staging root must be rejected: %v", err)
	}
	base.CertRoot = certRoot
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Service{Config: base}).Ensure(ctx, domain); err != context.Canceled {
		t.Fatalf("cancelled context must not execute Docker: %v", err)
	}
}
