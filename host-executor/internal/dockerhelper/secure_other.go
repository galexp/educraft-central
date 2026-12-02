//go:build !linux

package dockerhelper

import (
	"fmt"
	"os"
	"path/filepath"
)

func secureParent(path string) error {
	d := filepath.Dir(path)
	if err := os.MkdirAll(d, 0750); err != nil {
		return err
	}
	return verifyOwnedDir(d)
}

func ensureLockDir(path string) error {
	if err := os.MkdirAll(path, 0750); err != nil {
		return err
	}
	return verifyOwnedDir(path)
}

func openOwnedLock(path string) (*os.File, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return nil, fmt.Errorf("lock path is unsafe")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	pathInfo, pathErr := os.Lstat(path)
	fileInfo, fileErr := f.Stat()
	if pathErr != nil || fileErr != nil || pathInfo.Mode()&os.ModeSymlink != 0 || !pathInfo.Mode().IsRegular() || !os.SameFile(pathInfo, fileInfo) {
		f.Close()
		return nil, fmt.Errorf("lock path is unsafe")
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func readStateFile(path string) ([]byte, error) { return os.ReadFile(path) }

func writeStateFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".docker-state-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func openAuditFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
}
func validateAuditFile(*os.File) error { return nil }
