package connectivity

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func durableFixture(t *testing.T) (*DurableSimulator, ConnectivityPlan, Policy) {
	t.Helper()
	d := t.TempDir()
	s, err := NewDurableSimulator(filepath.Join(d, "state.json"), filepath.Join(d, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	return s, p, pol
}

func TestDurableSimulationSurvivesRestartAndRejectsReplay(t *testing.T) {
	dir := t.TempDir()
	statePath, auditPath := filepath.Join(dir, "state.json"), filepath.Join(dir, "audit.jsonl")
	s, err := NewDurableSimulator(statePath, auditPath)
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	e := envelope(t, p, OperationGateway)
	first, err := s.Simulate(context.Background(), e, pol, []byte(testKey), "active", "")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := NewDurableSimulator(statePath, auditPath)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := s2.Simulate(context.Background(), e, pol, []byte(testKey), "active", "")
	if err != nil || !retry.Replayed || retry.State != first.State {
		t.Fatalf("restart retry: %+v %v", retry, err)
	}
	other := e
	other.Nonce = "nonce-other"
	other.IdempotencyKey = "idem-other"
	other.Plan.Gateway.Domain = "other.example.com"
	if _, err := s2.Simulate(context.Background(), other, pol, []byte(testKey), "active", ""); err == nil {
		t.Fatal("tampered plan accepted after restart")
	}
}

func TestDurableSimulationFailsClosedOnCorruptStateAndUnsafeFiles(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	audit := filepath.Join(dir, "audit.jsonl")
	if err := os.WriteFile(state, []byte("not-json"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewDurableSimulator(state, audit)
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	if _, err := s.Simulate(context.Background(), envelope(t, p, OperationGateway), pol, []byte(testKey), "active", ""); err == nil {
		t.Fatal("corrupt state accepted")
	}
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("{}"), 0666); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDurableSimulator(state, audit); err == nil {
		t.Fatal("unsafe state permissions accepted")
	}
}

func TestDurableSimulationSerializesConcurrentRetries(t *testing.T) {
	s, p, pol := durableFixture(t)
	e := envelope(t, p, OperationGateway)
	const n = 8
	results := make(chan SimulationResult, n)
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.Simulate(context.Background(), e, pol, []byte(testKey), "active", "")
			results <- r
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	for r := range results {
		if r.RealApplied || r.State != ActiveSimulated {
			t.Fatalf("bad concurrent result: %+v", r)
		}
		count++
	}
	if count != n {
		t.Fatalf("got %d results", count)
	}
}

func TestDurableSimulationIndependentStoresShareCrossProcessLocks(t *testing.T) {
	dir := t.TempDir()
	state, audit := filepath.Join(dir, "state.json"), filepath.Join(dir, "audit.jsonl")
	one, err := NewDurableSimulator(state, audit)
	if err != nil {
		t.Fatal(err)
	}
	two, err := NewDurableSimulator(state, audit)
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	e := envelope(t, p, OperationGateway)
	results := make(chan error, 2)
	go func() {
		_, err := one.Simulate(context.Background(), e, pol, []byte(testKey), "active", "")
		results <- err
	}()
	go func() {
		_, err := two.Simulate(context.Background(), e, pol, []byte(testKey), "active", "")
		results <- err
	}()
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
}

func TestDurableSimulationRecoveryIsExplicitAndNonDestructive(t *testing.T) {
	dir := t.TempDir()
	s, err := NewDurableSimulator(filepath.Join(dir, "state.json"), filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	e := envelope(t, p, OperationGateway)
	failed, err := s.Simulate(context.Background(), e, pol, []byte(testKey), "active", "activate")
	if err != nil {
		t.Fatal(err)
	}
	if failed.State != RecoveryRequired {
		t.Fatalf("state = %s", failed.State)
	}
	recovered, err := s.Recover(context.Background(), e.Identity.Slug, failed.OperationKey)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.State != Revoked {
		t.Fatalf("recovery state = %s", recovered.State)
	}
	if _, err := s.Recover(context.Background(), e.Identity.Slug, failed.OperationKey); err == nil {
		t.Fatal("recovery was not single-use")
	}
}

func TestDurableSimulationRejectsCrossSchoolDomainAndEgressAdoption(t *testing.T) {
	dir := t.TempDir()
	s, err := NewDurableSimulator(filepath.Join(dir, "state.json"), filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	first := envelope(t, p, OperationGateway)
	if _, err := s.Simulate(context.Background(), first, pol, []byte(testKey), "active", ""); err != nil {
		t.Fatal(err)
	}
	secondPlan, secondPol := fixture()
	secondPlan.Identity.Slug = "beta-school"
	secondPlan.Identity.Project = ProjectPrefix + secondPlan.Identity.Slug
	secondPlan.Gateway.Domain = first.Plan.Gateway.Domain
	secondPlan.Gateway.Endpoint.EndpointID = "endpoint-beta"
	secondPlan.Gateway.Endpoint.WebResourceID = "web-beta"
	secondPlan.Gateway.Endpoint.LoopbackAddr = "127.0.0.2"
	secondPlan.Egress.MySQL.Schema = "educraft_school_beta-school"
	secondPlan.Egress.MySQL.Username = "ec_beta-school"
	secondPlan.Egress.MySQL.Credential = "credref-beta-school-mysql"
	secondPlan.Egress.Redis.Credential = "credref-beta-school-redis"
	secondPlan.Credentials = []CredentialReference{{ReferenceID: secondPlan.Egress.MySQL.Credential, Kind: "mysql", Owner: secondPlan.Identity.Slug, ExpiresAt: time.Now().Add(time.Hour)}, {ReferenceID: secondPlan.Egress.Redis.Credential, Kind: "redis", Owner: secondPlan.Identity.Slug, ExpiresAt: time.Now().Add(time.Hour)}}
	secondPol.ApprovedDomains[first.Plan.Gateway.Domain] = true
	second := envelope(t, secondPlan, OperationGateway)
	if _, err := s.Simulate(context.Background(), second, secondPol, []byte(testKey), "active", ""); err == nil {
		t.Fatal("cross-school domain adopted")
	}
}

func TestDurableSimulationAuditFailureDoesNotBecomeReplayableSuccess(t *testing.T) {
	dir := t.TempDir()
	s, err := NewDurableSimulator(filepath.Join(dir, "state.json"), filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	e := envelope(t, p, OperationGateway)
	if _, err := s.Simulate(context.Background(), e, pol, []byte(testKey), "active", "audit"); err == nil {
		t.Fatal("audit failure accepted")
	}
	if _, err := s.Simulate(context.Background(), e, pol, []byte(testKey), "active", ""); err == nil {
		t.Fatal("operation without audit was replayable")
	}
}

func TestDurableSimulationCrashBetweenStateAndAuditRequiresRecovery(t *testing.T) {
	dir := t.TempDir()
	statePath, auditPath := filepath.Join(dir, "state.json"), filepath.Join(dir, "audit.jsonl")
	s, err := NewDurableSimulator(statePath, auditPath)
	if err != nil {
		t.Fatal(err)
	}
	p, pol := fixture()
	e := envelope(t, p, OperationGateway)
	first, err := s.Simulate(context.Background(), e, pol, []byte(testKey), "active", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(auditPath); err != nil {
		t.Fatal(err)
	}
	s2, err := NewDurableSimulator(statePath, auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Simulate(context.Background(), e, pol, []byte(testKey), "active", ""); err == nil {
		t.Fatal("missing audit was accepted")
	}
	recovered, err := s2.Recover(context.Background(), e.Identity.Slug, first.OperationKey)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.State != Revoked {
		t.Fatalf("state = %s", recovered.State)
	}
}

func TestDurableSimulationRevokesOwnedGatewayAndEgress(t *testing.T) {
	s, p, pol := durableFixture(t)
	e := envelope(t, p, OperationGateway)
	active, err := s.Simulate(context.Background(), e, pol, []byte(testKey), "active", "")
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := s.Revoke(context.Background(), e.Identity.Slug, active.OperationKey)
	if err != nil {
		t.Fatal(err)
	}
	if revoked.State != Revoked {
		t.Fatalf("state = %s", revoked.State)
	}
	if _, err := s.Revoke(context.Background(), e.Identity.Slug, active.OperationKey); err == nil {
		t.Fatal("revocation repeated")
	}
}

func TestDurableSimulationRejectsSymlinkAndHardlinkSecurityFiles(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "outside")
	if err := os.WriteFile(target, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state.json")
	if err := os.Symlink(target, state); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDurableSimulator(state, filepath.Join(dir, "audit.jsonl")); err == nil {
		t.Fatal("state symlink accepted")
	}
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, state); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDurableSimulator(state, filepath.Join(dir, "audit.jsonl")); err == nil {
		t.Fatal("hard-linked state accepted")
	}
}
