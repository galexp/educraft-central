//go:build linux

package dockerhelper

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestObserveRootlessPathsCapturesSocketIdentityAndPresence(t *testing.T) {
	s, _ := rootlessSpec(t)
	shortRoot, err := os.MkdirTemp("/tmp", "he-rl-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(shortRoot)
	s.SocketPath = filepath.Join(shortRoot, "docker.sock")
	listener, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	obs, err := ObserveRootlessPaths(s)
	if err != nil {
		t.Fatal(err)
	}
	if !obs.SocketIsUnix || obs.SocketIsSymlink || !obs.DataRootExists || !obs.RuntimeDirExists {
		t.Fatalf("unexpected path observation: %+v", obs)
	}
	if filepath.Clean(obs.SocketCanonical) != filepath.Clean(s.SocketPath) {
		t.Fatalf("socket canonical path = %q, want %q", obs.SocketCanonical, s.SocketPath)
	}
	if obs.SocketOwnerUID == 0 && os.Geteuid() != 0 {
		t.Fatal("socket owner was not observed")
	}
}
