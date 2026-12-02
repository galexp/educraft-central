package dockerhelper

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/auth"
)

func serviceFixture(t *testing.T) (*Service, DockerOperationEnvelope) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pol := fixturePolicy()
	pol.DeploymentRoot = root
	c := ServiceConfig{SocketPath: filepath.Join(root, "run", "docker-helper.sock"), StatePath: filepath.Join(root, "state", "operations.json"), AuditPath: filepath.Join(root, "audit", "events.jsonl"), ServiceUser: "docker-helper-test", AllowedUIDs: map[uint32]bool{uint32(os.Getuid()): true}, PeerPolicy: "all", MaxConcurrent: 2, MaxPerMinute: 100, Policy: pol}
	s, err := NewService(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	p := fixturePlan()
	p.DeploymentDir = filepath.Join(root, p.SchoolSlug)
	p.ComposePath = filepath.Join(p.DeploymentDir, "compose.yml")
	hash, _ := CanonicalPlanHash(p)
	e := DockerOperationEnvelope{Version: 1, Nonce: "nonce-1", IdempotencyKey: "idem-1", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: OperationValidate, PlanHash: hash, Plan: p, KeyID: pol.SigningKeyID}
	e, err = SignEnvelope(e, []byte(pol.SigningKey))
	if err != nil {
		t.Fatal(err)
	}
	return s, e
}

func callService(s *Service, e DockerOperationEnvelope) *httptest.ResponseRecorder {
	b, _ := json.Marshal(e)
	r := httptest.NewRequest(http.MethodPost, "/v1/docker/validate", bytes.NewReader(b))
	r = r.WithContext(auth.WithCredentials(r.Context(), auth.Credentials{UID: uint32(os.Getuid()), GIDAvailable: true}))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestReadOnlyValidationAndIdempotency(t *testing.T) {
	s, e := serviceFixture(t)
	w := callService(s, e)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got validationResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Valid || !got.DryRun || got.State != "validated" {
		t.Fatalf("unexpected response: %+v", got)
	}
	// A retry with a new nonce but the same scoped idempotency key is safe.
	retry := e
	retry.Nonce = "nonce-2"
	retry, _ = SignEnvelope(retry, []byte(s.Config.Policy.SigningKey))
	if w = callService(s, retry); w.Code != http.StatusOK {
		t.Fatalf("idempotent retry status %d: %s", w.Code, w.Body.String())
	}
	conflict := retry
	conflict.Plan.Resources.MemoryMB++
	conflict.PlanHash, _ = CanonicalPlanHash(conflict.Plan)
	conflict, _ = SignEnvelope(conflict, []byte(s.Config.Policy.SigningKey))
	if w = callService(s, conflict); w.Code != http.StatusConflict {
		t.Fatalf("conflicting retry status %d", w.Code)
	}
	other := e
	other.IdempotencyKey = "idem-2"
	other, _ = SignEnvelope(other, []byte(s.Config.Policy.SigningKey))
	if w = callService(s, other); w.Code != http.StatusConflict {
		t.Fatalf("nonce replay status %d", w.Code)
	}
}

func TestReplayProtectionSurvivesRestartAndConcurrentRetries(t *testing.T) {
	s, e := serviceFixture(t)
	if w := callService(s, e); w.Code != http.StatusOK {
		t.Fatalf("initial status %d", w.Code)
	}
	c := s.Config
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := NewService(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if w := callService(s2, e); w.Code != http.StatusOK {
		t.Fatalf("restart retry status %d: %s", w.Code, w.Body.String())
	}
	const n = 2
	statuses := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); statuses <- callService(s2, e).Code }()
	}
	wg.Wait()
	close(statuses)
	for status := range statuses {
		if status != http.StatusOK {
			t.Fatalf("concurrent retry status %d", status)
		}
	}
}

func TestReadOnlyEndpointsAndStrictRequests(t *testing.T) {
	s, e := serviceFixture(t)
	r := httptest.NewRequest(http.MethodGet, "/v1/healthz", nil).WithContext(auth.WithCredentials(context.Background(), auth.Credentials{UID: uint32(os.Getuid()), GIDAvailable: true}))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"docker_daemon":false`) {
		t.Fatalf("health response: %d %s", w.Code, w.Body.String())
	}
	bad := callService(s, e)
	_ = bad
	b, _ := json.Marshal(e)
	r = httptest.NewRequest(http.MethodPost, "/v1/docker/validate", bytes.NewReader(append(b, b...))).WithContext(auth.WithCredentials(context.Background(), auth.Credentials{UID: uint32(os.Getuid()), GIDAvailable: true}))
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON status %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/v1/docker/start", nil).WithContext(auth.WithCredentials(context.Background(), auth.Credentials{UID: uint32(os.Getuid()), GIDAvailable: true}))
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("mutation endpoint exposed: %d", w.Code)
	}
}

func TestUnauthorizedPeerAndCorruptStateFailClosed(t *testing.T) {
	s, _ := serviceFixture(t)
	r := httptest.NewRequest(http.MethodGet, "/v1/healthz", nil).WithContext(auth.WithCredentials(context.Background(), auth.Credentials{UID: uint32(os.Getuid()) + 1, GIDAvailable: true}))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized status %d", w.Code)
	}
	_ = s.Close()
	state := s.Config.StatePath
	if err := os.WriteFile(state, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(s.Config); err == nil {
		t.Fatal("corrupt state accepted")
	}
}

func TestPeerPolicyRejectsInvalidAndRootConfiguration(t *testing.T) {
	s, _ := serviceFixture(t)
	invalid := s.Config
	invalid.PeerPolicy = "invalid"
	if err := invalid.Validate(); err == nil {
		t.Fatal("invalid peer policy accepted")
	}
	root := s.Config
	root.AllowedUIDs = map[uint32]bool{0: true}
	if err := root.Validate(); err == nil {
		t.Fatal("root UID policy accepted")
	}
	root = s.Config
	root.AllowedGIDs = map[uint32]bool{0: true}
	if err := root.Validate(); err == nil {
		t.Fatal("root GID policy accepted")
	}
}

func TestSchoolLockRejectsSymlinkedLockDirectoryAndFile(t *testing.T) {
	s, _ := serviceFixture(t)
	locks := filepath.Join(filepath.Dir(s.Config.StatePath), ".locks")
	target := filepath.Join(t.TempDir(), "outside")
	if err := os.Symlink(filepath.Dir(target), locks); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := s.state.lockSchool("alpha-school"); err == nil {
		t.Fatal("symlinked lock directory accepted")
	}
	_ = os.Remove(locks)
	if err := os.Mkdir(locks, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(locks, "alpha-school.lock")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := s.state.lockSchool("alpha-school"); err == nil {
		t.Fatal("symlinked lock file accepted")
	}
}
