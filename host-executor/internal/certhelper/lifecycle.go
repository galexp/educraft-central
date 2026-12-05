package certhelper

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ChallengeActivator is a privileged Linux-side adapter. It must atomically
// install an HTTP-only challenge vhost, validate/reload nginx and restore the
// prior state when cleanup is invoked. It must not touch production until
// implemented and reviewed for the actual host mounts.
type ChallengeActivator interface {
	ActivateChallenge(ctx context.Context, domain, configuration string) (cleanup func(context.Context) error, err error)
}

// CertificateVerifier validates the staged certificate material. A staging
// chain is deliberately not trusted for browser-facing production traffic.
type CertificateVerifier interface {
	Verify(ctx context.Context, domain string, certRoot string) error
}

// Lifecycle runs an isolated, staging-only issuance sequence. It is deliberately
// separate from the daemon's existing Issuer until an audited Linux activator
// and cross-process lock are available.
type Lifecycle struct {
	Config    Config
	Challenge ChallengeActivator
	Issuer    Issuer
	Verifier  CertificateVerifier
}

func (l Lifecycle) Ensure(ctx context.Context, domain string) (result Result, err error) {
	if err := ValidateDomain(domain, l.Config.AllowedDomains); err != nil {
		return Result{}, err
	}
	if !l.Config.Staging {
		return Result{}, errors.New("production issuance disabled")
	}
	if l.Challenge == nil || l.Issuer == nil || l.Verifier == nil {
		return Result{}, errors.New("incomplete certificate lifecycle")
	}
	if !filepath.IsAbs(l.Config.CertRoot) || filepath.Base(filepath.Clean(l.Config.CertRoot)) == "" || !containsStaging(filepath.Base(filepath.Clean(l.Config.CertRoot))) {
		return Result{}, errors.New("isolated staging root required")
	}
	cfg, err := ChallengeServerConfig(domain, l.Config.AllowedDomains)
	if err != nil {
		return Result{}, err
	}
	cleanup, err := l.Challenge.ActivateChallenge(ctx, domain, cfg)
	if err != nil {
		return Result{}, fmt.Errorf("challenge activation failed: %w", err)
	}
	if cleanup == nil {
		return Result{}, errors.New("challenge activation returned no rollback")
	}
	defer func() {
		// Cleanup must still be attempted if the request was cancelled.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if cleanupErr := cleanup(cleanupCtx); cleanupErr != nil {
			result = Result{}
			err = errors.Join(err, fmt.Errorf("challenge cleanup failed: %w", cleanupErr))
		}
	}()
	result, err = l.Issuer.Ensure(ctx, domain)
	if err != nil {
		return Result{}, err
	}
	if result.Domain != domain {
		return Result{}, errors.New("issued certificate domain mismatch")
	}
	if err := l.Verifier.Verify(ctx, domain, l.Config.CertRoot); err != nil {
		return Result{}, fmt.Errorf("certificate verification failed: %w", err)
	}
	return result, nil
}

func containsStaging(name string) bool {
	for i := 0; i+7 <= len(name); i++ {
		if name[i:i+7] == "staging" {
			return true
		}
	}
	return false
}

// StagingMaterialVerifier checks hostname, expiry and private-key matching in
// the host-side staging lineage. It does not claim a staging CA is trusted.
type StagingMaterialVerifier struct{}

func (StagingMaterialVerifier) Verify(ctx context.Context, domain, certRoot string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(certRoot) || !containsStaging(filepath.Base(filepath.Clean(certRoot))) {
		return errors.New("staging certificate root required")
	}
	if err := ValidateDomain(domain, map[string]bool{domain: true}); err != nil {
		return err
	}
	live := filepath.Join(certRoot, "live", domain)
	certPath := filepath.Join(live, "fullchain.pem")
	keyPath := filepath.Join(live, "privkey.pem")
	// Only the fixed, server-derived paths are read. TLS load confirms the
	// private key matches the public certificate.
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return fmt.Errorf("invalid certificate material: %w", err)
	}
	if len(pair.Certificate) == 0 {
		return errors.New("empty certificate chain")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	if err := leaf.VerifyHostname(domain); err != nil {
		return fmt.Errorf("hostname verification failed: %w", err)
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return errors.New("certificate outside validity period")
	}
	// Ensure the directory is not simply a missing/stale location.
	if _, err := os.Stat(certPath); err != nil {
		return err
	}
	return nil
}
