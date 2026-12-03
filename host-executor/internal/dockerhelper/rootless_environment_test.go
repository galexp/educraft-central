package dockerhelper

import (
	"os"
	"path/filepath"
	"testing"
)

func rootlessSpec(t *testing.T) (RootlessEnvironmentSpec, string) {
	t.Helper()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	runtime := filepath.Join(root, "run")
	_ = os.Mkdir(data, 0750)
	_ = os.Mkdir(runtime, 0750)
	return RootlessEnvironmentSpec{SocketPath: filepath.Join(runtime, "docker.sock"), DataRoot: data, RuntimeDir: runtime, ServiceUID: 1001, ServiceGID: 1001, ExpectedDaemonID: "disposable-daemon", ProductionSockets: []string{"/var/run/docker.sock"}, ProductionRoots: []string{"/var/lib/docker", "/srv/educraft360"}}, root
}

func validRootlessObservation(s RootlessEnvironmentSpec) RootlessEnvironmentObservation {
	return RootlessEnvironmentObservation{Daemon: DockerDaemonIdentity{ID: s.ExpectedDaemonID, Rootless: true}, SocketOwnerUID: s.ServiceUID, SocketOwnerGID: s.ServiceGID, SocketMode: 0600, SocketIsUnix: true, SocketCanonical: s.SocketPath, DataRootOwnerUID: s.ServiceUID, DataRootOwnerGID: s.ServiceGID, DataRootMode: 0700, RuntimeDirOwnerUID: s.ServiceUID, RuntimeDirOwnerGID: s.ServiceGID, RuntimeDirMode: 0700, DataRootCanonical: s.DataRoot, RuntimeDirCanonical: s.RuntimeDir, RootlessServiceUID: s.ServiceUID, DataRootExists: true, RuntimeDirExists: true, FilesystemNamespaceIsolated: true, NetworkNamespaceIsolated: true}
}

func TestRootlessEnvironmentAcceptsIsolatedObservation(t *testing.T) {
	s, _ := rootlessSpec(t)
	if err := VerifyRootlessEnvironment(s, validRootlessObservation(s)); err != nil {
		t.Fatal(err)
	}
}

func TestRootlessEnvironmentRejectsUnsafeObservations(t *testing.T) {
	s, _ := rootlessSpec(t)
	cases := []func(*RootlessEnvironmentObservation){func(o *RootlessEnvironmentObservation) { o.Daemon.ID = "wrong" }, func(o *RootlessEnvironmentObservation) { o.Daemon.Rootless = false }, func(o *RootlessEnvironmentObservation) { o.SocketIsSymlink = true }, func(o *RootlessEnvironmentObservation) { o.SocketIsUnix = false }, func(o *RootlessEnvironmentObservation) { o.SocketOwnerUID = 0 }, func(o *RootlessEnvironmentObservation) { o.SocketOwnerGID = 0 }, func(o *RootlessEnvironmentObservation) { o.SocketMode = 0666 }, func(o *RootlessEnvironmentObservation) { o.DataRootOwnerUID = 0 }, func(o *RootlessEnvironmentObservation) { o.RuntimeDirMode = 0777 }, func(o *RootlessEnvironmentObservation) { o.DockerHost = "unix:///run/docker.sock" }, func(o *RootlessEnvironmentObservation) { o.DockerContext = "default" }, func(o *RootlessEnvironmentObservation) { o.SocketCanonical = "/var/run/docker.sock" }, func(o *RootlessEnvironmentObservation) { o.DataRootCanonical = "/var/lib/docker" }, func(o *RootlessEnvironmentObservation) { o.RootlessServiceUID = 0 }, func(o *RootlessEnvironmentObservation) { o.DataRootExists = false }, func(o *RootlessEnvironmentObservation) { o.RuntimeDirExists = false }, func(o *RootlessEnvironmentObservation) { o.FilesystemNamespaceIsolated = false }, func(o *RootlessEnvironmentObservation) { o.NetworkNamespaceIsolated = false }, func(o *RootlessEnvironmentObservation) { o.PrivilegedAccess = true }}
	for i, mutate := range cases {
		o := validRootlessObservation(s)
		mutate(&o)
		if err := VerifyRootlessEnvironment(s, o); err == nil {
			t.Fatalf("unsafe observation %d accepted", i)
		}
	}
}

func TestRootlessEnvironmentRejectsOverlappingProductionAndMissingPaths(t *testing.T) {
	s, _ := rootlessSpec(t)
	s.DataRoot = "/var/lib/docker/schools"
	if err := s.Validate(); err == nil {
		t.Fatal("production data-root overlap accepted")
	}
	s, _ = rootlessSpec(t)
	s.RuntimeDir = s.DataRoot
	if err := VerifyRootlessEnvironment(s, validRootlessObservation(s)); err == nil {
		t.Fatal("runtime/data overlap accepted")
	}
	s, _ = rootlessSpec(t)
	s.SocketPath = "/run/docker.sock"
	if err := s.Validate(); err == nil {
		t.Fatal("production socket accepted")
	}
}

func TestRootlessEnvironmentRejectsMissingGroupAndUnsafeSocketAlias(t *testing.T) {
	s, _ := rootlessSpec(t)
	s.ServiceGID = 0
	if err := s.Validate(); err == nil {
		t.Fatal("zero service group accepted")
	}
	s, _ = rootlessSpec(t)
	o := validRootlessObservation(s)
	o.SocketCanonical = filepath.Join(filepath.Dir(s.SocketPath), "other.sock")
	if err := VerifyRootlessEnvironment(s, o); err == nil {
		t.Fatal("alternate socket endpoint accepted")
	}
}

func TestRootlessEnvironmentRejectsMalformedProductionPaths(t *testing.T) {
	s, _ := rootlessSpec(t)
	s.ProductionSockets = []string{"docker.sock"}
	if err := s.Validate(); err == nil {
		t.Fatal("relative production socket accepted")
	}
	s, _ = rootlessSpec(t)
	s.ProductionRoots = []string{"var/lib/docker"}
	if err := s.Validate(); err == nil {
		t.Fatal("relative production root accepted")
	}
}
