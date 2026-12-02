//go:build linux

package dbhelper

import (
	"golang.org/x/sys/unix"
	"os"
)

func openSecureAudit(path string) (*os.File, error) {
	fd, e := unix.Open(path, unix.O_CREAT|unix.O_APPEND|unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(fd), path), nil
}
