//go:build !linux && !darwin

package auth

import "fmt"
import "net"

func PeerCredentials(net.Conn) (Credentials, error) {
	return Credentials{}, fmt.Errorf("unix peer credentials unsupported on this platform")
}
