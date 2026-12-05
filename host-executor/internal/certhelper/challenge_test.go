package certhelper

import (
	"strings"
	"testing"
)

func TestChallengeServerConfig(t *testing.T) {
	allowed := map[string]bool{"school.educraft360.com": true}
	conf, err := ChallengeServerConfig("school.educraft360.com", allowed)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"listen 80;", "server_name school.educraft360.com;", "location ^~ /.well-known/acme-challenge/", "root /var/www/certbot;", "try_files $uri =404;", "return 404;"} {
		if !strings.Contains(conf, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(conf, "listen 443") {
		t.Fatal("challenge config must not activate HTTPS")
	}
	name, err := ChallengeConfigFilename("school.educraft360.com", allowed)
	if err != nil || name != "school.educraft360.com.acme.conf" {
		t.Fatalf("name=%q err=%v", name, err)
	}
}

func TestChallengeServerConfigRejectsUntrustedDomains(t *testing.T) {
	allowed := map[string]bool{"school.educraft360.com": true}
	for _, domain := range []string{"other.educraft360.com", "school.educraft360.com;include /etc/passwd", "../school.educraft360.com", "SCHOOL.educraft360.com", "*.educraft360.com"} {
		if conf, err := ChallengeServerConfig(domain, allowed); err == nil || conf != "" {
			t.Errorf("accepted %q", domain)
		}
		if name, err := ChallengeConfigFilename(domain, allowed); err == nil || name != "" {
			t.Errorf("accepted filename %q", domain)
		}
	}
}
