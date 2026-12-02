package dockerhelper

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const appImage = "registry.example/app@sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const webImage = "registry.example/web@sha256:" + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func fixturePolicy() Policy {
	return Policy{ApprovedAppImages: map[string]bool{appImage: true}, ApprovedWebImages: map[string]bool{webImage: true}, ApprovedRoutingNetwork: "educraft360-school-routing", DeploymentRoot: "/var/lib/educraft360-test", ProjectPrefix: ProjectPrefix, MaxMemoryMB: 2048, MaxCPUs: 4, MaxPids: 512, MaxLogBytes: 1 << 20, MaxOperationTimeoutSec: 120, SigningKey: "test-signing-key", SigningKeyID: "active"}
}
func fixturePlan() DockerDeploymentPlan {
	p := DockerDeploymentPlan{Version: 1, SchoolSlug: "alpha-school", ProjectName: "educraft-school-alpha-school", ProjectPrefix: ProjectPrefix, AppImage: appImage, WebImage: webImage, Network: DockerNetworkPolicy{PrivateNetwork: "educraft-school-alpha-school_private", PrivateInternal: true, RoutingNetwork: "educraft360-school-routing", WebAlias: "educraft-school-alpha-school-web"}, Resources: DockerResourcePolicy{MemoryMB: 512, CPUs: 1, PidsLimit: 128, MaxLogBytes: 1 << 20, OperationTimeoutSec: 30, NoNewPrivileges: true}, DeploymentDir: "/var/lib/educraft360-test/alpha-school", ComposePath: "/var/lib/educraft360-test/alpha-school/compose.yml", Volumes: []DockerVolumePolicy{{Name: "educraft-school-alpha-school_storage", Persistent: true}, {Name: "educraft-school-alpha-school_bootstrap", Persistent: false}}}
	p.App = DockerContainerPolicy{Name: "educraft-school-alpha-school-app", Service: "app", Image: appImage, Networks: []string{p.Network.PrivateNetwork}, HealthCheck: DockerHealthCheck{Command: "php artisan about --only=environment >/dev/null", IntervalSeconds: 10, TimeoutSeconds: 3, Retries: 3}}
	p.App.Mounts = []DockerMount{{VolumeName: "educraft-school-alpha-school_storage", Target: "/var/www/html/storage"}, {VolumeName: "educraft-school-alpha-school_bootstrap", Target: "/var/www/html/bootstrap-cache"}}
	p.Web = DockerContainerPolicy{Name: "educraft-school-alpha-school-web", Service: "web", Image: webImage, Networks: []string{p.Network.PrivateNetwork}, Aliases: []string{p.Network.WebAlias}, HealthCheck: DockerHealthCheck{Command: "wget -qO- http://127.0.0.1/health >/dev/null", IntervalSeconds: 10, TimeoutSeconds: 3, Retries: 3}}
	return p
}

func TestValidPlanAndDerivedTopology(t *testing.T) {
	p := fixturePlan()
	r, e := ValidatePlan(p, fixturePolicy())
	if e != nil {
		t.Fatal(e)
	}
	if !r.Valid || r.PrivateNetwork != p.Network.PrivateNetwork || !r.Persistent {
		t.Fatalf("unexpected result: %+v", r)
	}
}
func TestInvalidSlugImagesNetworksAndLimits(t *testing.T) {
	cases := []func(*DockerDeploymentPlan, Policy){func(p *DockerDeploymentPlan, _ Policy) { p.SchoolSlug = "../escape" }, func(p *DockerDeploymentPlan, _ Policy) { p.AppImage = "registry/app:latest" }, func(p *DockerDeploymentPlan, _ Policy) { p.Network.RoutingNetwork = ProductionNetwork }, func(p *DockerDeploymentPlan, _ Policy) { p.Resources.MemoryMB = 99999 }, func(p *DockerDeploymentPlan, pol Policy) { pol.ApprovedAppImages = map[string]bool{}; _ = pol }}
	for i, mut := range cases[:4] {
		p := fixturePlan()
		pol := fixturePolicy()
		mut(&p, pol)
		if _, e := ValidatePlan(p, pol); e == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
	p := fixturePlan()
	pol := fixturePolicy()
	pol.ApprovedAppImages = map[string]bool{}
	if _, e := ValidatePlan(p, pol); e == nil {
		t.Fatal("empty allowlist accepted")
	}
}

func TestPrivateNetworkMustBeInternal(t *testing.T) {
	p := fixturePlan()
	p.Network.PrivateInternal = false
	if _, err := ValidatePlan(p, fixturePolicy()); err == nil {
		t.Fatal("non-internal private network accepted")
	}
}

func TestRoutingBridgeIsNotAContainerNetwork(t *testing.T) {
	p := fixturePlan()
	p.Web.Networks = []string{p.Network.PrivateNetwork, p.Network.RoutingNetwork}
	if _, err := ValidatePlan(p, fixturePolicy()); err == nil {
		t.Fatal("routing bridge membership accepted")
	}
}

func TestMaximumSlugAndNamingCollisionRejection(t *testing.T) {
	p := fixturePlan()
	p.SchoolSlug = strings.Repeat("a", 48)
	p.ProjectName = ProjectPrefix + p.SchoolSlug
	p.Network.PrivateNetwork = p.ProjectName + "_private"
	p.Network.WebAlias = p.ProjectName + "-web"
	p.App.Name = p.ProjectName + "-app"
	p.Web.Name = p.ProjectName + "-web"
	p.DeploymentDir = "/var/lib/educraft360-test/" + p.SchoolSlug
	p.ComposePath = p.DeploymentDir + "/compose.yml"
	p.Volumes[0].Name = p.ProjectName + "_storage"
	p.Volumes[1].Name = p.ProjectName + "_bootstrap"
	p.App.Mounts = []DockerMount{{VolumeName: p.ProjectName + "_storage", Target: "/var/www/html/storage"}, {VolumeName: p.ProjectName + "_bootstrap", Target: "/var/www/html/bootstrap-cache"}}
	p.App.Networks = []string{p.Network.PrivateNetwork}
	p.Web.Networks = []string{p.Network.PrivateNetwork}
	p.Web.Aliases = []string{p.Network.WebAlias}
	if _, e := ValidatePlan(p, fixturePolicy()); e != nil {
		t.Fatal(e)
	}
	p.ProjectName = ProjectPrefix + "other"
	if _, e := ValidatePlan(p, fixturePolicy()); e == nil {
		t.Fatal("derived naming collision accepted")
	}
}
func TestForbiddenContainerSettingsAndMounts(t *testing.T) {
	mutations := []func(*DockerDeploymentPlan){func(p *DockerDeploymentPlan) { p.App.Privileged = true }, func(p *DockerDeploymentPlan) { p.App.HostNetwork = true }, func(p *DockerDeploymentPlan) { p.App.Capabilities = []string{"NET_ADMIN"} }, func(p *DockerDeploymentPlan) { p.Web.PublishedPorts = []int{8080} }, func(p *DockerDeploymentPlan) { p.App.Command = []string{"sh", "-c", "docker rm -f"} }, func(p *DockerDeploymentPlan) { p.App.HostMounts = []string{"/etc:/etc"} }, func(p *DockerDeploymentPlan) {
		p.App.Mounts = []DockerMount{{VolumeName: "educraft-school-alpha-school_storage", Target: "/../../etc"}}
	}}
	for i, mut := range mutations {
		p := fixturePlan()
		mut(&p)
		if _, e := ValidatePlan(p, fixturePolicy()); e == nil {
			t.Fatalf("forbidden case %d accepted", i)
		}
	}
}
func TestCanonicalHashStableAndTamperDetected(t *testing.T) {
	p := fixturePlan()
	a, e := CanonicalPlanHash(p)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := CanonicalPlanHash(p)
	if a != b {
		t.Fatal("hash unstable")
	}
	p.MemoryMutationForTest()
	if h, _ := CanonicalPlanHash(p); h == a {
		t.Fatal("tampered plan retained hash")
	}
}
func (p *DockerDeploymentPlan) MemoryMutationForTest() { p.Resources.MemoryMB++ }
func TestStrictPlanDecodeRejectsUnknownTrailingAndOversized(t *testing.T) {
	b, _ := json.Marshal(fixturePlan())
	if _, e := DecodePlan(append(b, []byte("{}")...)); e == nil {
		t.Fatal("trailing JSON accepted")
	}
	if _, e := DecodePlan([]byte(`{"version":1,"unknown":true}`)); e == nil {
		t.Fatal("unknown field accepted")
	}
	if _, e := DecodePlan(make([]byte, maxJSONBytes+1)); e == nil {
		t.Fatal("oversized plan accepted")
	}
	if _, e := DecodePlan([]byte(`{"version":"one"}`)); e == nil {
		t.Fatal("invalid field type accepted")
	}
}
func TestEnvelopeSigningAndMetadataValidation(t *testing.T) {
	pol := fixturePolicy()
	p := fixturePlan()
	hash, _ := CanonicalPlanHash(p)
	e := DockerOperationEnvelope{Version: 1, Nonce: "nonce-1", IdempotencyKey: "idem-1", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: OperationValidate, PlanHash: hash, Plan: p, KeyID: pol.SigningKeyID}
	signed, err := SignEnvelope(e, []byte(pol.SigningKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = VerifyEnvelope(signed, pol, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	signed.Plan.Resources.MemoryMB++
	if _, err = VerifyEnvelope(signed, pol, time.Now().UTC()); err == nil {
		t.Fatal("tampered envelope accepted")
	}
	e.AuthorizedOperation = "arbitrary"
	if _, err = VerifyEnvelope(e, pol, time.Now().UTC()); err == nil {
		t.Fatal("arbitrary operation accepted")
	}
	expired := signed
	expired.ExpiresAt = time.Now().UTC().Add(-time.Second)
	if _, err = VerifyEnvelope(expired, pol, time.Now().UTC()); err == nil {
		t.Fatal("expired envelope accepted")
	}
	longNonce := signed
	longNonce.Nonce = strings.Repeat("n", 65)
	if _, err = VerifyEnvelope(longNonce, pol, time.Now().UTC()); err == nil {
		t.Fatal("oversized nonce accepted")
	}
}
func TestOwnershipProtectsPersistentResources(t *testing.T) {
	id := DockerResourceIdentity{Kind: "volume", Name: "educraft-school-alpha-school_storage", StableDeploymentID: "educraft-school-alpha-school", SchoolSlug: "alpha-school", ProjectName: "educraft-school-alpha-school", PlanHash: "hash", OperationNonce: "nonce", Persistent: true}
	if err := ValidateResourceOwnership(id, id, false); err == nil {
		t.Fatal("persistent rollback allowed")
	}
	other := id
	other.ProjectName = "educraft-school-other"
	if err := ValidateResourceOwnership(id, other, true); err == nil {
		t.Fatal("other school ownership accepted")
	}
}
