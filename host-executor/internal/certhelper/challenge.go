package certhelper

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ChallengeServerConfig renders a temporary HTTP-only virtual host for a
// previously authorised school. The caller must arrange safe installation,
// nginx -t, activation, and rollback; this function performs no I/O.
// The Nginx container must already mount the Certbot webroot at
// /var/www/certbot. Do not use this config as an HTTPS virtual host.
func ChallengeServerConfig(domain string, allowed map[string]bool) (string, error) {
	if err := ValidateDomain(domain, allowed); err != nil {
		return "", err
	}
	return fmt.Sprintf(`server {
    listen 80;
    server_name %s;

    location ^~ /.well-known/acme-challenge/ {
        root /var/www/certbot;
        default_type text/plain;
        try_files $uri =404;
    }

    location / {
        return 404;
    }
}
`, domain), nil
}

// ChallengeConfigFilename produces a relative filename, never an absolute
// path. The privileged installer must still enforce directory ownership and
// atomic replacement when it eventually writes the configuration.
func ChallengeConfigFilename(domain string, allowed map[string]bool) (string, error) {
	if err := ValidateDomain(domain, allowed); err != nil {
		return "", err
	}
	name := domain + ".acme.conf"
	if filepath.Base(name) != name || strings.ContainsAny(name, `/\\`) {
		return "", errors.New("invalid challenge filename")
	}
	return name, nil
}
