package infra

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateLetsEncryptPaths(t *testing.T) {
	root := t.TempDir()
	domain := "school.example.com"

	live := filepath.Join(root, "live", domain)
	archive := filepath.Join(root, "archive", domain)

	for _, dir := range []string{live, archive} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{"fullchain.pem", "privkey.pem"} {
		target := filepath.Join(archive, name)
		if err := os.WriteFile(target, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(live, name)); err != nil {
			t.Fatal(err)
		}
	}

	cert, key, err := ValidateLetsEncryptPaths(root, domain)
	if err != nil {
		t.Fatal(err)
	}

	if cert != "/etc/letsencrypt/live/"+domain+"/fullchain.pem" ||
		key != "/etc/letsencrypt/live/"+domain+"/privkey.pem" {
		t.Fatalf("unexpected certificate paths: %q %q", cert, key)
	}

	if _, _, err := ValidateLetsEncryptPaths(root, "../other"); err == nil {
		t.Fatal("expected invalid domain rejection")
	}

	outside := filepath.Join(t.TempDir(), "outside.pem")
	if err := os.WriteFile(outside, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(live, "privkey.pem")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(live, "privkey.pem")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ValidateLetsEncryptPaths(root, domain); err == nil {
		t.Fatal("expected symlink escape rejection")
	}
}
