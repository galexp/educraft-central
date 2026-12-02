//go:build linux

package dockerhelper

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinuxReadOnlyHelperUnixSocketIntegration(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pol := fixturePolicy()
	pol.DeploymentRoot = root
	c := ServiceConfig{SocketPath: filepath.Join(root, "docker-helper.sock"), StatePath: filepath.Join(root, "state.json"), AuditPath: filepath.Join(root, "audit.jsonl"), ServiceUser: "docker-helper-test", AllowedUIDs: map[uint32]bool{uint32(os.Getuid()): true}, AllowedGIDs: map[uint32]bool{uint32(os.Getgid()): true}, PeerPolicy: "all", Policy: pol, MaxConcurrent: 2, MaxPerMinute: 20}
	s, err := NewService(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer s.Close()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err = os.Stat(c.SocketPath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err = os.Stat(c.SocketPath); err != nil {
		t.Fatal("socket did not start")
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return net.Dial("unix", c.SocketPath) }}}
	res, err := client.Get("http://docker-helper/v1/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("health status %d", res.StatusCode)
	}
	b, _ := json.Marshal(mustSignedFixture(t, pol, root))
	req, _ := http.NewRequest(http.MethodPost, "http://docker-helper/v1/docker/validate", strings.NewReader(string(b)))
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("validation status %d: %s", res.StatusCode, body)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("helper did not stop")
	}
}

func mustSignedFixture(t *testing.T, p Policy, root string) DockerOperationEnvelope {
	t.Helper()
	plan := fixturePlan()
	plan.DeploymentDir = filepath.Join(root, plan.SchoolSlug)
	plan.ComposePath = filepath.Join(plan.DeploymentDir, "compose.yml")
	h, _ := CanonicalPlanHash(plan)
	e := DockerOperationEnvelope{Version: 1, Nonce: "linux-nonce", IdempotencyKey: "linux-idem", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: OperationValidate, PlanHash: h, Plan: plan, KeyID: p.SigningKeyID}
	e, err := SignEnvelope(e, []byte(p.SigningKey))
	if err != nil {
		t.Fatal(err)
	}
	return e
}
