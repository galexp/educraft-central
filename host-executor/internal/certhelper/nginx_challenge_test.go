package certhelper

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestChallengeAdapterRejectsUnapprovedTemplate(t *testing.T) {
	root := t.TempDir()
	a := NginxChallengeAdapter{SchoolConfigDir: root, AllowedDomains: map[string]bool{"school.educraft360.com": true}}
	if _, err := a.ActivateChallenge(context.Background(), "school.educraft360.com", "server { listen 80; }"); err == nil {
		t.Fatal("unapproved template accepted")
	}
}
func TestChallengeAdapterRejectsExistingFile(t *testing.T) {
	root := t.TempDir()
	domain := "school.educraft360.com"
	a := NginxChallengeAdapter{SchoolConfigDir: root, AllowedDomains: map[string]bool{domain: true}}
	cfg, _ := ChallengeServerConfig(domain, a.AllowedDomains)
	name, _ := ChallengeConfigFilename(domain, a.AllowedDomains)
	if err := os.WriteFile(filepath.Join(root, name), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ActivateChallenge(context.Background(), domain, cfg); err == nil {
		t.Fatal("existing configuration overwritten")
	}
}
func TestValidateNginxConfigPath(t *testing.T) {
	if err := ValidateNginxConfigPath("/schools", "/schools/school.conf"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateNginxConfigPath("/schools", "/etc/nginx/default.conf"); err == nil {
		t.Fatal("outside path accepted")
	}
}
