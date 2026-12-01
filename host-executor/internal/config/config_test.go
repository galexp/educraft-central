package config

import "testing"

func TestValidateFailsClosed(t *testing.T) {
	c := Config{SocketPath: "/run/executor.sock", DeploymentRoot: "/srv/schools", RoutingNetwork: "educraft360-school-routing", AllowedUIDs: map[uint32]bool{1000: true}, AppImages: map[string]bool{"app@sha256:" + repeat('a', 64): true}, WebImages: map[string]bool{"web@sha256:" + repeat('b', 64): true}, MaxMemoryMB: 1, MaxCPUs: 1, AuditLogPath: "/var/log/executor/audit.jsonl", ServiceUser: "educraft-executor"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.AllowedUIDs = nil
	if err := c.Validate(); err == nil {
		t.Fatal("missing peer policy accepted")
	}
}
func repeat(r byte, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = r
	}
	return string(b)
}
