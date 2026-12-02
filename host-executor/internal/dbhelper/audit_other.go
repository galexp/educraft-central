//go:build !linux

package dbhelper

import "os"

func openSecureAudit(path string) (*os.File, error) {
	if i, e := os.Lstat(path); e == nil && (i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular()) {
		return nil, os.ErrPermission
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
}
