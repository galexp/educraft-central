package security

import (
	"fmt"
	"net/url"
	"strings"
)

func SQLIdentifier(value string) error {
	if len(value) < 1 || len(value) > 64 {
		return fmt.Errorf("invalid SQL identifier")
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_') {
			return fmt.Errorf("invalid SQL identifier")
		}
	}
	return nil
}

func Slug(value string) error {
	if len(value) < 2 || len(value) > 48 || value[0] == '-' || value[len(value)-1] == '-' {
		return fmt.Errorf("invalid deployment slug")
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return fmt.Errorf("invalid deployment slug")
		}
	}
	return nil
}
func Domain(value string, allowed []string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" && parsed.Path != "/" {
		return fmt.Errorf("invalid HTTPS school domain")
	}
	if len(allowed) == 0 {
		return nil
	}
	host := strings.ToLower(parsed.Hostname())
	for _, suffix := range allowed {
		suffix = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(suffix)), ".")
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return nil
		}
	}
	return fmt.Errorf("school domain is outside the allowed domain list")
}
