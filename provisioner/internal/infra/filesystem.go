package infra

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/techknights/educraft360-central/provisioner/internal/security"
)

type SecureFilesystem struct {
	Root     string
	UID, GID int
}

func (f SecureFilesystem) deploymentPath(slug string) (string, error) {
	if err := security.Slug(slug); err != nil {
		return "", err
	}
	root, err := filepath.Abs(f.Root)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("deployment root is a symlink")
	}
	target := filepath.Join(root, slug)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", errors.New("deployment path escapes root")
	}
	if existing, err := os.Lstat(target); err == nil && existing.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("deployment path is a symlink")
	}
	return target, nil
}
func (f SecureFilesystem) Prepare(ctx context.Context, slug string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	target, err := f.deploymentPath(slug)
	if err != nil {
		return err
	}
	if info, statErr := os.Stat(target); statErr == nil && info.IsDir() {
		if _, markerErr := os.Stat(filepath.Join(target, ".educraft-provisioner")); markerErr != nil {
			return errors.New("existing deployment is not managed by this provisioner")
		}
	}
	for _, dir := range []string{"", "storage", "bootstrap-cache", "config", "nginx"} {
		path := filepath.Join(target, dir)
		if err := os.MkdirAll(path, 0750); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("unsafe deployment directory")
		}
		if f.UID >= 0 && f.GID >= 0 {
			if err := os.Chown(path, f.UID, f.GID); err != nil {
				return err
			}
		}
	}
	marker := filepath.Join(target, ".educraft-provisioner")
	if _, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err != nil && !os.IsExist(err) {
		return err
	}
	return nil
}
func (f SecureFilesystem) WriteAtomic(ctx context.Context, path string, data []byte, mode uint32) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	if filepath.IsAbs(path) == false {
		return errors.New("atomic path must be absolute")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".provisioner-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(os.FileMode(mode)); err == nil {
		_, err = tmp.Write(data)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
func (f SecureFilesystem) Read(ctx context.Context, path string) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("read path must be absolute")
	}
	return os.ReadFile(path)
}
func GenerateAppKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "base64:" + base64.RawStdEncoding.EncodeToString(b), nil
}
func GenerateSecret(length int) (string, error) {
	if length < 24 {
		length = 32
	}
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func RenderEnv(appKey, dbName, dbUser, dbPassword string) []byte {
	return []byte(fmt.Sprintf("APP_KEY=%s\nDB_DATABASE=%s\nDB_USERNAME=%s\nDB_PASSWORD=%s\n", appKey, dbName, dbUser, dbPassword))
}

func RenderCredentialRefEnv(appKey, credentialRef string) []byte {
	return []byte(fmt.Sprintf("APP_KEY=%s\nDB_CREDENTIAL_REF=%s\n", appKey, credentialRef))
}
