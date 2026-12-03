package dockerhelper

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// RootlessEnvironmentSpec describes the disposable daemon boundary. It is
// intentionally separate from Docker API configuration and has no mutation
// or daemon-start capability.
type RootlessEnvironmentSpec struct {
	SocketPath        string   `json:"socket_path"`
	DataRoot          string   `json:"data_root"`
	RuntimeDir        string   `json:"runtime_dir"`
	ServiceUID        uint32   `json:"service_uid"`
	ServiceGID        uint32   `json:"service_gid"`
	ExpectedDaemonID  string   `json:"expected_daemon_id"`
	ProductionSockets []string `json:"production_sockets"`
	ProductionRoots   []string `json:"production_roots"`
}

type RootlessEnvironmentObservation struct {
	Daemon                      DockerDaemonIdentity
	SocketOwnerUID              uint32
	SocketOwnerGID              uint32
	SocketMode                  os.FileMode
	SocketCanonical             string
	SocketIsUnix                bool
	SocketIsSymlink             bool
	DataRootOwnerUID            uint32
	DataRootOwnerGID            uint32
	DataRootMode                os.FileMode
	RuntimeDirOwnerUID          uint32
	RuntimeDirOwnerGID          uint32
	RuntimeDirMode              os.FileMode
	DataRootCanonical           string
	RuntimeDirCanonical         string
	DockerHost                  string
	DockerContext               string
	RootlessServiceUID          uint32
	DataRootExists              bool
	RuntimeDirExists            bool
	FilesystemNamespaceIsolated bool
	NetworkNamespaceIsolated    bool
	PrivilegedAccess            bool
}

func (s RootlessEnvironmentSpec) Validate() error {
	for name, path := range map[string]string{"socket": s.SocketPath, "data root": s.DataRoot, "runtime directory": s.RuntimeDir} {
		if path == "" || !filepath.IsAbs(path) {
			return fmt.Errorf("absolute %s is required", name)
		}
	}
	if s.ServiceUID == 0 {
		return fmt.Errorf("root service identity is prohibited")
	}
	if s.ServiceGID == 0 {
		return fmt.Errorf("root service group is prohibited")
	}
	if !safeMeta(s.ExpectedDaemonID) {
		return fmt.Errorf("expected daemon identity is required")
	}
	if filepath.Clean(s.SocketPath) == "/var/run/docker.sock" || filepath.Clean(s.SocketPath) == "/run/docker.sock" {
		return fmt.Errorf("production Docker socket is prohibited")
	}
	for _, path := range s.ProductionSockets {
		if path == "" || !filepath.IsAbs(path) {
			return fmt.Errorf("absolute production socket path is required")
		}
		if pathsOverlap(filepath.Clean(s.SocketPath), filepath.Clean(path)) || pathsOverlap(filepath.Dir(filepath.Clean(s.SocketPath)), filepath.Clean(path)) {
			return fmt.Errorf("socket overlaps production socket")
		}
	}
	for _, path := range s.ProductionRoots {
		if path == "" || !filepath.IsAbs(path) {
			return fmt.Errorf("absolute production root is required")
		}
		if pathsOverlap(s.DataRoot, path) || pathsOverlap(s.RuntimeDir, path) {
			return fmt.Errorf("root overlaps production path")
		}
	}
	return nil
}

func VerifyRootlessEnvironment(s RootlessEnvironmentSpec, o RootlessEnvironmentObservation) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if o.SocketIsSymlink || !o.SocketIsUnix || o.SocketOwnerUID != s.ServiceUID || o.SocketOwnerGID != s.ServiceGID || o.SocketMode.Perm()&0007 != 0 {
		return fmt.Errorf("rootless socket identity or permissions are unsafe")
	}
	if o.DataRootOwnerUID != s.ServiceUID || o.DataRootOwnerGID != s.ServiceGID || o.RuntimeDirOwnerUID != s.ServiceUID || o.RuntimeDirOwnerGID != s.ServiceGID || o.DataRootMode.Perm()&0007 != 0 || o.RuntimeDirMode.Perm()&0007 != 0 {
		return fmt.Errorf("rootless path ownership or permissions are unsafe")
	}
	if o.Daemon.ID == "" || o.Daemon.ID != s.ExpectedDaemonID {
		return fmt.Errorf("rootless daemon identity mismatch")
	}
	if !o.Daemon.Rootless || o.RootlessServiceUID == 0 || o.RootlessServiceUID != s.ServiceUID {
		return fmt.Errorf("daemon is not independently rootless")
	}
	if o.DockerHost != "" || o.DockerContext != "" {
		return fmt.Errorf("ambient Docker configuration is not allowed")
	}
	// A symlink-free socket must resolve to the exact configured endpoint. A
	// merely "safe-looking" alternate socket is not sufficient evidence of
	// daemon identity and could be swapped between observation and use.
	if o.SocketCanonical == "" || filepath.Clean(o.SocketCanonical) != filepath.Clean(s.SocketPath) || pathsOverlap(o.SocketCanonical, "/run/docker.sock") || pathsOverlap(o.SocketCanonical, "/var/run/docker.sock") {
		return fmt.Errorf("socket canonical identity is unsafe")
	}
	if !o.DataRootExists || !o.RuntimeDirExists {
		return fmt.Errorf("rootless isolation paths are unavailable")
	}
	if !o.FilesystemNamespaceIsolated || !o.NetworkNamespaceIsolated || o.PrivilegedAccess {
		return fmt.Errorf("rootless namespace or privilege isolation is not verified")
	}
	if o.DataRootCanonical == "" || o.RuntimeDirCanonical == "" {
		return fmt.Errorf("canonical isolation paths are unavailable")
	}
	if pathsOverlap(o.DataRootCanonical, o.RuntimeDirCanonical) {
		return fmt.Errorf("data root and runtime directory overlap")
	}
	for _, production := range s.ProductionRoots {
		if pathsOverlap(o.DataRootCanonical, production) || pathsOverlap(o.RuntimeDirCanonical, production) {
			return fmt.Errorf("rootless environment overlaps production root")
		}
	}
	return nil
}

func ObserveRootlessPaths(s RootlessEnvironmentSpec) (RootlessEnvironmentObservation, error) {
	if err := s.Validate(); err != nil {
		return RootlessEnvironmentObservation{}, err
	}
	obs := RootlessEnvironmentObservation{}
	for _, path := range []string{s.SocketPath, s.DataRoot, s.RuntimeDir} {
		info, err := os.Lstat(path)
		if err != nil {
			return obs, fmt.Errorf("required rootless path unavailable: %w", err)
		}
		if path == s.SocketPath {
			obs.SocketIsSymlink = info.Mode()&os.ModeSymlink != 0
			obs.SocketIsUnix = info.Mode()&os.ModeSocket != 0
			obs.SocketMode = info.Mode()
			obs.SocketCanonical, err = filepath.EvalSymlinks(path)
			if err != nil {
				return obs, fmt.Errorf("socket canonical path unavailable: %w", err)
			}
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				obs.SocketOwnerUID = st.Uid
				obs.SocketOwnerGID = st.Gid
			}
		} else if path == s.DataRoot {
			obs.DataRootExists = true
			obs.DataRootMode = info.Mode()
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				obs.DataRootOwnerUID = st.Uid
				obs.DataRootOwnerGID = st.Gid
			}
			obs.DataRootCanonical, err = filepath.EvalSymlinks(path)
			if err != nil {
				return obs, err
			}
		} else {
			obs.RuntimeDirExists = true
			obs.RuntimeDirMode = info.Mode()
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				obs.RuntimeDirOwnerUID = st.Uid
				obs.RuntimeDirOwnerGID = st.Gid
			}
			obs.RuntimeDirCanonical, err = filepath.EvalSymlinks(path)
			if err != nil {
				return obs, err
			}
		}
	}
	return obs, nil
}

func pathsOverlap(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	rel, err := filepath.Rel(a, b)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	rel, err = filepath.Rel(b, a)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
