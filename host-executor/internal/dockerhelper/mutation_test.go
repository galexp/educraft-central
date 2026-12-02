package dockerhelper

import (
	"sync"
	"testing"
	"time"
)

func mutationRequest(t *testing.T, operation string) MutationRequest {
	t.Helper()
	plan := fixturePlan()
	hash, err := CanonicalPlanHash(plan)
	if err != nil {
		t.Fatal(err)
	}
	return MutationRequest{Version: 1, Operation: operation, SchoolSlug: plan.SchoolSlug, ProjectName: plan.ProjectName, PlanHash: hash, Nonce: "mutation-nonce", IdempotencyKey: "mutation-idem", Plan: plan}
}

func TestBuildMutationPlanIsDeterministicAndPrivate(t *testing.T) {
	req := mutationRequest(t, MutationCreateWeb)
	a, err := BuildMutationPlan(req, fixturePolicy())
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildMutationPlan(req, fixturePolicy())
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Resources) != 1 || a.Resources[0].Name != req.Plan.Web.Name {
		t.Fatalf("unexpected web plan: %+v", a)
	}
	if a.Resources[0].Labels["educraft360.plan_hash"] != req.PlanHash || a.Resources[0].Labels["educraft360.operation_nonce"] != req.Nonce {
		t.Fatal("ownership labels incomplete")
	}
	if len(a.Dependencies) != 1 || a.Dependencies[0] != req.Plan.Network.PrivateNetwork {
		t.Fatal("web dependency is not private network")
	}
	if a.Resources[0].Name != b.Resources[0].Name || a.Resources[0].Labels["educraft360.plan_hash"] != b.Resources[0].Labels["educraft360.plan_hash"] {
		t.Fatal("planner is not deterministic")
	}
	bad := req
	bad.Plan.Network.RoutingNetwork = ProductionNetwork
	bad.PlanHash, _ = CanonicalPlanHash(bad.Plan)
	if _, err := BuildMutationPlan(bad, fixturePolicy()); err == nil {
		t.Fatal("production network accepted")
	}
}

func TestSimulatorIdempotencyOwnershipAndPersistentRollback(t *testing.T) {
	sim := NewSimulator()
	req := mutationRequest(t, MutationPrepareVolume)
	first, err := sim.Execute(req, fixturePolicy())
	if err != nil {
		t.Fatal(err)
	}
	if first.Operation.State != LifecyclePrepared {
		t.Fatal(first.Operation.State)
	}
	retry, err := sim.Execute(req, fixturePolicy())
	if err != nil || !retry.Reused {
		t.Fatalf("retry: %+v %v", retry, err)
	}
	conflict := req
	conflict.Plan.Resources.MemoryMB++
	conflict.PlanHash, _ = CanonicalPlanHash(conflict.Plan)
	if _, err = sim.Execute(conflict, fixturePolicy()); err == nil {
		t.Fatal("conflicting idempotency key accepted")
	}
	other := req
	other.IdempotencyKey = "other"
	if _, err = sim.Execute(other, fixturePolicy()); err == nil {
		t.Fatal("nonce replay accepted")
	}
	for _, v := range req.Plan.Volumes {
		if resource, ok := sim.Resource("volume", v.Name); !ok || resource.Persistent != v.Persistent {
			t.Fatalf("volume state missing: %s", v.Name)
		}
	}
	if err = sim.Rollback(req.SchoolSlug, req.ProjectName, req.PlanHash, req.Nonce); err != nil {
		t.Fatal(err)
	}
	if _, ok := sim.Resource("volume", req.Plan.Volumes[0].Name); !ok {
		t.Fatal("persistent volume was removed")
	}
	if _, ok := sim.Resource("volume", req.Plan.Volumes[1].Name); ok {
		t.Fatal("ephemeral volume was not removed")
	}
	// A later operation may reuse the same owned persistent volume without
	// inheriting the original transaction nonce.
	reinstall := req
	reinstall.Nonce = "reinstall-nonce"
	reinstall.IdempotencyKey = "reinstall-idem"
	if _, err := sim.Execute(reinstall, fixturePolicy()); err != nil {
		t.Fatalf("persistent reinstall rejected: %v", err)
	}
	persistent := req.Plan.Volumes[0]
	expected := DockerResourceIdentity{Kind: "volume", Name: persistent.Name, StableDeploymentID: req.ProjectName, SchoolSlug: req.SchoolSlug, ProjectName: req.ProjectName, PlanHash: req.PlanHash, OperationNonce: "reinstall-nonce", Persistent: true}
	observed := expected
	observed.OperationNonce = req.Nonce
	observed.PlanHash = "upgraded-plan-hash"
	if err := ValidatePersistentResourceOwnership(expected, observed); err != nil {
		t.Fatalf("persistent retry ownership rejected: %v", err)
	}
}

func TestLifecycleTransitionsFailClosed(t *testing.T) {
	if !validLifecycleTransition(LifecyclePrepared, LifecycleCreated) || !validLifecycleTransition(LifecycleStarted, LifecycleHealthy) {
		t.Fatal("valid lifecycle transition rejected")
	}
	for _, pair := range [][2]MutationLifecycle{{LifecycleHealthy, LifecyclePrepared}, {LifecycleRecovery, LifecycleStarted}, {LifecycleFailed, LifecycleCreated}} {
		if validLifecycleTransition(pair[0], pair[1]) {
			t.Fatalf("invalid transition accepted: %s -> %s", pair[0], pair[1])
		}
	}
	sim := NewSimulator()
	req := mutationRequest(t, MutationPrepareNetwork)
	first, err := sim.Execute(req, fixturePolicy())
	if err != nil {
		t.Fatal(err)
	}
	key := "network:" + req.Plan.Network.PrivateNetwork
	resource := sim.resources[key]
	resource.State = LifecycleHealthy
	sim.resources[key] = resource
	stale := req
	stale.Nonce = "stale-nonce"
	stale.IdempotencyKey = "stale-idem"
	if _, err = sim.Execute(stale, fixturePolicy()); err == nil {
		t.Fatal("stale lifecycle operation accepted")
	}
	_ = first
}

func TestSimulatorFailureRecoveryAndConcurrentRetries(t *testing.T) {
	sim := NewSimulator()
	sim.FailAfter = LifecycleCreated
	req := mutationRequest(t, MutationCreateApp)
	if _, err := sim.Execute(req, fixturePolicy()); err == nil {
		t.Fatal("failure injection did not fail")
	}
	sim.FailAfter = ""
	if got, ok := sim.Resource("container", req.Plan.App.Name); !ok || got.State != LifecycleRecovery {
		t.Fatalf("recovery state missing: %+v %v", got, ok)
	}
	sim = NewSimulator()
	req.IdempotencyKey = "concurrent"
	req.Nonce = "concurrent-nonce"
	const n = 8
	results := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := sim.Execute(req, fixturePolicy()); results <- err }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestSimulatorRejectsForeignResourceAdoptionAndEnvelopeAuthorization(t *testing.T) {
	sim := NewSimulator()
	req := mutationRequest(t, MutationPrepareNetwork)
	plan, _ := BuildMutationPlan(req, fixturePolicy())
	foreign := plan.Resources[0]
	foreign.SchoolSlug = "other-school"
	foreign.ProjectName = ProjectPrefix + foreign.SchoolSlug
	sim.resources["network:"+foreign.Name] = SimResource{PlannedResource: foreign, State: LifecycleCreated}
	if _, err := sim.Execute(req, fixturePolicy()); err == nil {
		t.Fatal("foreign resource adopted")
	}
	planHash, _ := CanonicalPlanHash(req.Plan)
	env := DockerOperationEnvelope{Version: 1, Nonce: req.Nonce + "-signed", IdempotencyKey: req.IdempotencyKey + "-signed", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: MutationPrepareNetwork, PlanHash: planHash, Plan: req.Plan, KeyID: fixturePolicy().SigningKeyID}
	signed, err := SignEnvelope(env, []byte(fixturePolicy().SigningKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SimulateEnvelope(signed, fixturePolicy(), NewSimulator()); err != nil {
		t.Fatal(err)
	}
	signed.AuthorizedOperation = "docker_exec"
	if _, err = SimulateEnvelope(signed, fixturePolicy(), NewSimulator()); err == nil {
		t.Fatal("unauthorized operation accepted")
	}
}
