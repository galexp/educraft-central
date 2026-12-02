//go:build !linux

package fshelper

import "os"

func openSecureAudit(path string) (*os.File, error) {
	i, err := os.Lstat(path)
	if err == nil && (i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular()) {
		return nil, os.ErrPermission
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
}
