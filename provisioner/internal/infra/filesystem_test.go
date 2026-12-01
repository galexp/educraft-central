package infra

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSecureFilesystemRejectsSymlinkDeployment(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "school")); err != nil {
		t.Skip("symlinks unavailable")
	}
	fs := SecureFilesystem{Root: root}
	if err := fs.Prepare(context.Background(), "school"); err == nil {
		t.Fatal("symlink deployment was accepted")
	}
}
func TestSecureFilesystemGeneratesSecrets(t *testing.T) {
	one, err := GenerateAppKey()
	if err != nil || len(one) < 20 {
		t.Fatal("app key generation failed")
	}
	two, err := GenerateSecret(32)
	if err != nil || one == two {
		t.Fatal("secret generation failed")
	}
	if string(RenderEnv(one, "educraft_school", "school_user", two)) == "" {
		t.Fatal("env rendering failed")
	}
}
