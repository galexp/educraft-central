package certhelper

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

type lifecycleChallenge struct {
	activated, cleaned bool
	cleanupError       error
}

func (f *lifecycleChallenge) ActivateChallenge(_ context.Context, _ string, cfg string) (func(context.Context) error, error) {
	f.activated = true
	if !strings.Contains(cfg, "/.well-known/acme-challenge/") {
		return nil, errors.New("missing challenge")
	}
	return func(context.Context) error { f.cleaned = true; return f.cleanupError }, nil
}

type lifecycleIssuer struct {
	result Result
	err    error
	called bool
}

func (f *lifecycleIssuer) Ensure(_ context.Context, _ string) (Result, error) {
	f.called = true
	return f.result, f.err
}

type lifecycleVerifier struct {
	called bool
	err    error
}

func (f *lifecycleVerifier) Verify(_ context.Context, _, _ string) error { f.called = true; return f.err }
func TestLifecycleStagingSuccessAndCleanup(t *testing.T) {
	domain := "school.educraft360.com"
	c := &lifecycleChallenge{}
	i := &lifecycleIssuer{result: Result{Domain: domain}}
	v := &lifecycleVerifier{}
	l := Lifecycle{Config: Config{AllowedDomains: map[string]bool{domain: true}, Staging: true, CertRoot: filepath.Join(t.TempDir(), "cert-staging")}, Challenge: c, Issuer: i, Verifier: v}
	if _, err := l.Ensure(context.Background(), domain); err != nil {
		t.Fatal(err)
	}
	if !c.activated || !c.cleaned || !i.called || !v.called {
		t.Fatal("lifecycle did not complete")
	}
}
func TestLifecycleFailureAndCleanup(t *testing.T) {
	domain := "school.educraft360.com"
	c := &lifecycleChallenge{}
	i := &lifecycleIssuer{err: errors.New("certbot failed")}
	v := &lifecycleVerifier{}
	l := Lifecycle{Config: Config{AllowedDomains: map[string]bool{domain: true}, Staging: true, CertRoot: filepath.Join(t.TempDir(), "cert-staging")}, Challenge: c, Issuer: i, Verifier: v}
	if _, err := l.Ensure(context.Background(), domain); err == nil {
		t.Fatal("expected failure")
	}
	if !c.cleaned || v.called {
		t.Fatal("failed issuance must clean up without verification")
	}
	c = &lifecycleChallenge{cleanupError: errors.New("reload failed")}
	i = &lifecycleIssuer{result: Result{Domain: domain}}
	l.Challenge = c
	l.Issuer = i
	if _, err := l.Ensure(context.Background(), domain); err == nil || !strings.Contains(err.Error(), "cleanup") {
		t.Fatalf("cleanup failure must be reported: %v", err)
	}
}
func TestLifecycleFailsClosed(t *testing.T) {
	domain := "school.educraft360.com"
	c := &lifecycleChallenge{}
	i := &lifecycleIssuer{}
	v := &lifecycleVerifier{}
	l := Lifecycle{Config: Config{AllowedDomains: map[string]bool{domain: true}, CertRoot: "/tmp/cert-staging"}, Challenge: c, Issuer: i, Verifier: v}
	if _, err := l.Ensure(context.Background(), domain); err == nil {
		t.Fatal("production must fail")
	}
	if c.activated || i.called {
		t.Fatal("must not activate")
	}
	l.Config.Staging = true
	if _, err := l.Ensure(context.Background(), "unknown.educraft360.com"); err == nil {
		t.Fatal("unauthorized domain must fail")
	}
}
