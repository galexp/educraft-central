//go:build linux

package auth

import (
	"fmt"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

func PeerCredentials(conn net.Conn) (Credentials, error) {
	uc, ok := conn.(syscall.Conn)
	if !ok {
		return Credentials{}, fmt.Errorf("connection does not expose socket")
	}
	var out Credentials
	var controlErr error
	raw, err := uc.SyscallConn()
	if err != nil {
		return out, err
	}
	err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e != nil {
			controlErr = e
			return
		}
		out = Credentials{UID: cred.Uid, GID: cred.Gid, GIDAvailable: true}
	})
	if err != nil {
		return out, err
	}
	return out, controlErr
}
