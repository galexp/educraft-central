//go:build darwin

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
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if e != nil {
			controlErr = e
			return
		}
		// macOS xucred exposes the peer UID but not a trustworthy peer GID.
		// Leave GIDAvailable false so GID-restricted policy fails closed.
		out = Credentials{UID: cred.Uid, GIDAvailable: false}
	})
	if err != nil {
		return out, err
	}
	return out, controlErr
}
