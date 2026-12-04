package certhelper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var domainPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$`)

// Config is only for isolated staging validation. Production issuance must be
// implemented behind a separately authenticated privileged helper.
type Config struct {
	CertbotImage   string
	CertRoot       string
	ChallengeRoot  string
	AllowedDomains map[string]bool
	Staging        bool
}

type Service struct{ Config Config }
type Result struct{ Domain, CertFile, KeyFile string }

func ValidateDomain(domain string, allowed map[string]bool) error {
	if len(domain) > 253 || !domainPattern.MatchString(domain) {
		return errors.New("invalid certificate domain")
	}
	for _, label := range strings.Split(domain, ".") {
		if len(label) > 63 {
			return errors.New("certificate domain label too long")
		}
	}
	if !allowed[domain] {
		return errors.New("certificate domain is not authorized")
	}
	return nil
}

// The lock serializes issuance within this process. Cross-process locking is
// still required in the future privileged helper before production activation.
var issuanceMu sync.Mutex

func (s Service) Ensure(ctx context.Context, domain string) (Result, error) {
	c := s.Config
	if err := ValidateDomain(domain, c.AllowedDomains); err != nil {
		return Result{}, err
	}
	if !c.Staging {
		return Result{}, errors.New("production certificate issuance is not enabled")
	}
	if c.CertbotImage != "certbot/certbot:v5.10.0" {
		return Result{}, errors.New("unapproved Certbot image")
	}
	if !filepath.IsAbs(c.CertRoot) || !filepath.IsAbs(c.ChallengeRoot) || filepath.Clean(c.CertRoot) == filepath.Clean(c.ChallengeRoot) {
		return Result{}, errors.New("invalid Certbot mount configuration")
	}
	for _, root := range []string{c.CertRoot, c.ChallengeRoot} {
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return Result{}, errors.New("invalid Certbot directory")
		}
	}
	// Never let this staging-only scaffold write into the production lineage.
	if !strings.Contains(filepath.Base(filepath.Clean(c.CertRoot)), "staging") {
		return Result{}, errors.New("staging requires a dedicated staging certificate directory")
	}
	issuanceMu.Lock()
	defer issuanceMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	args := []string{
		"run", "--rm", "--network", "bridge", "--security-opt", "no-new-privileges",
		"--mount", "type=bind,source=" + c.CertRoot + ",target=/etc/letsencrypt",
		"--mount", "type=bind,source=" + c.ChallengeRoot + ",target=/var/www/certbot",
		c.CertbotImage, "certonly", "--webroot", "-w", "/var/www/certbot",
		"--non-interactive", "--agree-tos", "--register-unsafely-without-email",
		"--cert-name", domain, "-d", domain, "--staging",
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		// Avoid returning potentially sensitive subprocess output to API callers.
		return Result{}, fmt.Errorf("staging certificate issuance failed: %w", err)
	}
	_ = output
	return Result{Domain: domain,
		CertFile: filepath.Join("/etc/letsencrypt/live", domain, "fullchain.pem"),
		KeyFile:  filepath.Join("/etc/letsencrypt/live", domain, "privkey.pem"),
	}, nil
}
