package connectivity

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const testKey = "connectivity-test-key"

func fixture() (ConnectivityPlan, Policy) {
	now := time.Now().UTC().Add(time.Hour)
	p := ConnectivityPlan{Version: 1, Identity: Identity{SchoolID: "school-1", SchoolCode: "SCHOOL-001", Slug: "alpha-school", Project: ProjectPrefix + "alpha-school"}, Gateway: GatewayPolicy{Domain: "alpha.example.com", Endpoint: Endpoint{EndpointID: "endpoint-alpha", AddressFamily: "ipv4", LoopbackAddr: "127.0.0.1", Port: 41001, WebResourceID: "web-resource-alpha"}, Owner: EndpointOwnership{DeploymentID: "deploy-alpha", PlanHash: "pending", ExpiresAt: now}}, Egress: EgressPolicy{MySQL: MySQLEgressPolicy{Destination: "mysql-egress", Port: 3306, Schema: "educraft_school_alpha-school", Username: "ec_alpha-school", Credential: "credref-alpha-school-db", MaxConns: 5}, Redis: RedisEgressPolicy{Destination: "redis-egress", Port: 6379, ACL: "acl-alpha", KeyPrefix: "alpha-school:", Credential: "credref-alpha-school-redis", MaxConns: 5}}, Credentials: []CredentialReference{{ReferenceID: "credref-alpha-school-db", Kind: "mysql", Owner: "alpha-school", ExpiresAt: now}, {ReferenceID: "credref-alpha-school-redis", Kind: "redis", Owner: "alpha-school", ExpiresAt: now}}}
	hash, _ := CanonicalPlanHash(p)
	p.Gateway.Owner.PlanHash = hash
	return p, Policy{ApprovedDomains: map[string]bool{"alpha.example.com": true}, ApprovedMySQLTargets: map[string]bool{"mysql-egress": true}, ApprovedRedisTargets: map[string]bool{"redis-egress": true}, ApprovedRedisACLs: map[string]bool{"acl-alpha": true}, ApprovedRoutingName: "educraft360-school-routing", MaxConnections: 20}
}

func envelope(t *testing.T, p ConnectivityPlan, op string) OperationEnvelope {
	t.Helper()
	h, err := CanonicalPlanHash(p)
	if err != nil {
		t.Fatal(err)
	}
	e := OperationEnvelope{Version: 1, Operation: op, Nonce: "nonce-1", IdempotencyKey: "idem-1", ExpiresAt: time.Now().UTC().Add(5 * time.Minute), PlanHash: h, Identity: p.Identity, Plan: p, KeyID: "active"}
	e, err = SignEnvelope(e, []byte(testKey))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestValidConnectivityPlanAndCanonicalHash(t *testing.T) {
	p, pol := fixture()
	if err := ValidatePlan(p, pol); err != nil {
		t.Fatal(err)
	}
	a, err := CanonicalPlanHash(p)
	if err != nil {
		t.Fatal(err)
	}
	p.Gateway.Owner.PlanHash = "different-operation-reference"
	b, err := CanonicalPlanHash(p)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("operation ownership metadata changed plan hash")
	}
}

func TestConnectivityPlanDecoderRejectsUnknownAndTrailingJSON(t *testing.T) {
	p, _ := fixture()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePlan(append(b, []byte(`{"x":1}`)...)); err == nil {
		t.Fatal("trailing plan JSON accepted")
	}
	if _, err := DecodePlan([]byte(`{"version":1,"unknown":true}`)); err == nil {
		t.Fatal("unknown plan field accepted")
	}
	if _, err := DecodePlan([]byte(`{"version":1,"version":1}`)); err == nil {
		t.Fatal("duplicate plan key accepted")
	}
}

func TestConnectivityRejectsUnsafeRoutingAndSSRF(t *testing.T) {
	cases := []func(*ConnectivityPlan, *Policy){
		func(p *ConnectivityPlan, _ *Policy) { p.Gateway.Domain = "*.example.com" },
		func(p *ConnectivityPlan, _ *Policy) { p.Gateway.Endpoint.LoopbackAddr = "169.254.169.254" },
		func(p *ConnectivityPlan, _ *Policy) { p.Gateway.Endpoint.AddressFamily = "host" },
		func(p *ConnectivityPlan, _ *Policy) { p.Egress.MySQL.Destination = "127.0.0.1" },
		func(p *ConnectivityPlan, pol *Policy) { pol.ApprovedRoutingName = ProductionNetwork },
		func(p *ConnectivityPlan, _ *Policy) { p.Egress.Redis.KeyPrefix = "other-school:" },
		func(p *ConnectivityPlan, _ *Policy) { p.Gateway.RoutingNetwork = ProductionNetwork },
	}
	for i, mutate := range cases {
		p, pol := fixture()
		mutate(&p, &pol)
		if err := ValidatePlan(p, pol); err == nil {
			t.Fatalf("unsafe case %d accepted", i)
		}
	}
}

func TestConnectivityEnvelopeStrictAndReplaySimulation(t *testing.T) {
	p, pol := fixture()
	e := envelope(t, p, OperationGateway)
	if err := VerifyEnvelope(e, pol, []byte(testKey), "active", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := VerifyEnvelope(e, pol, nil, "active", time.Now().UTC()); err == nil {
		t.Fatal("empty signing key accepted")
	}
	b, _ := json.Marshal(e)
	if _, err := DecodeEnvelope(append(b, []byte(`{"extra":true}`)...)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	s := NewSimulator()
	result, err := s.Simulate(e, pol, []byte(testKey), "active", "")
	if err != nil || result.State != ActiveSimulated || result.RealApplied {
		t.Fatalf("simulation: %+v %v", result, err)
	}
	retry, err := s.Simulate(e, pol, []byte(testKey), "active", "")
	if err != nil || !retry.Replayed {
		t.Fatalf("retry: %+v %v", retry, err)
	}
	conflict := e
	conflict.IdempotencyKey = "idem-1"
	conflict.Plan = p
	conflict.Plan.Gateway.Domain = "other.example.com"
	if _, err := s.Simulate(conflict, pol, []byte(testKey), "active", ""); err == nil {
		t.Fatal("conflicting request accepted")
	}
}

func TestConnectivitySimulationFailureRequiresRecovery(t *testing.T) {
	p, pol := fixture()
	e := envelope(t, p, OperationActivate)
	r, err := NewSimulator().Simulate(e, pol, []byte(testKey), "active", "activate")
	if err != nil || r.State != RecoveryRequired || r.RealApplied {
		t.Fatalf("failure simulation: %+v %v", r, err)
	}
}

func TestConnectivityRejectsEndpointAddressReuseAcrossSchools(t *testing.T) {
	p, pol := fixture()
	first := envelope(t, p, OperationGateway)
	s := NewSimulator()
	if _, err := s.Simulate(first, pol, []byte(testKey), "active", ""); err != nil {
		t.Fatal(err)
	}
	other := p
	other.Identity = Identity{SchoolID: "school-2", SchoolCode: "SCHOOL-002", Slug: "beta-school", Project: ProjectPrefix + "beta-school"}
	other.Gateway.Domain = "beta.example.com"
	other.Gateway.Endpoint.EndpointID = "endpoint-beta"
	other.Gateway.Endpoint.WebResourceID = "web-resource-beta"
	other.Gateway.Owner.DeploymentID = "deploy-beta"
	other.Gateway.Owner.PlanHash = "pending"
	other.Egress.MySQL.Schema = "educraft_beta_school"
	other.Egress.MySQL.Username = "school_beta-school"
	other.Egress.MySQL.Credential = "credref-beta-school-db"
	other.Egress.Redis.KeyPrefix = "beta-school:"
	other.Egress.Redis.Credential = "credref-beta-school-redis"
	for i := range other.Credentials {
		other.Credentials[i].ReferenceID = strings.Replace(other.Credentials[i].ReferenceID, "alpha-school", "beta-school", 1)
		other.Credentials[i].Owner = "beta-school"
	}
	hash, _ := CanonicalPlanHash(other)
	other.Gateway.Owner.PlanHash = hash
	pol.ApprovedDomains["beta.example.com"] = true
	second := envelope(t, other, OperationGateway)
	if _, err := s.Simulate(second, pol, []byte(testKey), "active", ""); err == nil {
		t.Fatal("endpoint address reused across schools")
	}
}

func TestConnectivityLifecycleTransitionsAreExplicit(t *testing.T) {
	if !ValidTransition(Planned, Validated) || !ValidTransition(ActivationPending, ActiveSimulated) || !ValidTransition(ActiveSimulated, Revoked) || ValidTransition(Revoked, ActiveSimulated) || ValidTransition(Planned, ActiveSimulated) {
		t.Fatal("invalid lifecycle transition policy")
	}
}
