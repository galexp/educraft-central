package infra

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var certificateDomainPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$`)

// ValidateLetsEncryptPaths verifies certificate paths against a trusted
// host-side Let's Encrypt root and returns Nginx-visible live paths.
func ValidateLetsEncryptPaths(root, domain string) (string, string, error) {
	if !certificateDomainPattern.MatchString(domain) || len(domain) > 253 {
		return "", "", fmt.Errorf("invalid certificate domain")
	}

	for _, label := range strings.Split(domain, ".") {
		if len(label) > 63 {
			return "", "", fmt.Errorf("certificate domain label too long")
		}
	}

	root = filepath.Clean(root)
	if !filepath.IsAbs(root) {
		return "", "", fmt.Errorf("certificate root must be absolute")
	}

	names := []string{"fullchain.pem", "privkey.pem"}
	for _, name := range names {
		livePath := filepath.Join(root, "live", domain, name)
		resolved, err := filepath.EvalSymlinks(livePath)
		if err != nil {
			return "", "", fmt.Errorf("certificate file unavailable: %w", err)
		}

		archiveDir, err := filepath.EvalSymlinks(
			filepath.Join(root, "archive", domain),
		)
		if err != nil {
			return "", "", fmt.Errorf("certificate archive unavailable: %w", err)
		}
		rel, err := filepath.Rel(archiveDir, resolved)
		if err != nil || rel == "." || rel == ".." ||
			strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", "", fmt.Errorf("certificate path escapes trusted archive")
		}

		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() {
			return "", "", fmt.Errorf("certificate file is not regular")
		}
	}

	base := filepath.Join("/etc/letsencrypt/live", domain)
	return filepath.Join(base, "fullchain.pem"),
		filepath.Join(base, "privkey.pem"), nil
}
