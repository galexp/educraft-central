package dockerhelper

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const maxJSONBytes = 128 << 10

var approvedOperations = map[string]bool{
	OperationValidate: true, OperationPrepare: true, OperationStart: true, OperationHealth: true, OperationRollback: true, MutationStop: true, MutationRecover: true,
	MutationPrepareNetwork: true, MutationPrepareVolume: true, MutationCreateApp: true,
	MutationCreateWeb: true, MutationStart: true,
}

func ValidatePolicy(p Policy) error {
	if p.ProjectPrefix != ProjectPrefix || p.ApprovedRoutingNetwork == "" || p.ApprovedRoutingNetwork == ProductionNetwork {
		return fmt.Errorf("docker policy identity or routing network is invalid")
	}
	if len(p.ApprovedAppImages) == 0 || len(p.ApprovedWebImages) == 0 {
		return fmt.Errorf("image allowlists must be non-empty")
	}
	for image := range p.ApprovedAppImages {
		if !immutableDigest(image) {
			return fmt.Errorf("invalid app image allowlist")
		}
	}
	for image := range p.ApprovedWebImages {
		if !immutableDigest(image) {
			return fmt.Errorf("invalid web image allowlist")
		}
	}
	if p.MaxMemoryMB <= 0 || p.MaxCPUs <= 0 || p.MaxPids <= 0 || p.MaxLogBytes <= 0 || p.MaxOperationTimeoutSec <= 0 {
		return fmt.Errorf("resource policy is incomplete")
	}
	if p.SigningKey == "" || p.SigningKeyID == "" {
		return fmt.Errorf("signing policy is incomplete")
	}
	return nil
}

func ValidatePlan(plan DockerDeploymentPlan, p Policy) (DockerValidationResult, error) {
	if err := ValidatePolicy(p); err != nil {
		return DockerValidationResult{}, err
	}
	if plan.Version != 1 || !validSlug(plan.SchoolSlug) || plan.ProjectPrefix != ProjectPrefix || plan.ProjectName != ProjectPrefix+plan.SchoolSlug {
		return DockerValidationResult{}, fmt.Errorf("invalid stable school identity")
	}
	if !p.ApprovedAppImages[plan.AppImage] || !p.ApprovedWebImages[plan.WebImage] || !immutableDigest(plan.AppImage) || !immutableDigest(plan.WebImage) {
		return DockerValidationResult{}, fmt.Errorf("image is not an approved immutable digest")
	}
	private := plan.ProjectName + "_private"
	alias := plan.ProjectName + "-web"
	if plan.Network.PrivateNetwork != private || !plan.Network.PrivateInternal || plan.Network.RoutingNetwork != p.ApprovedRoutingNetwork || plan.Network.RoutingNetwork == ProductionNetwork || plan.Network.WebAlias != alias {
		return DockerValidationResult{}, fmt.Errorf("network identity is invalid")
	}
	if err := validatePaths(plan, p); err != nil {
		return DockerValidationResult{}, err
	}
	if err := validateResources(plan.Resources, p); err != nil {
		return DockerValidationResult{}, err
	}
	if err := validateContainers(plan, private, alias); err != nil {
		return DockerValidationResult{}, err
	}
	if err := validateVolumes(plan); err != nil {
		return DockerValidationResult{}, err
	}
	hash, err := CanonicalPlanHash(plan)
	if err != nil {
		return DockerValidationResult{}, err
	}
	stable := plan.ProjectName
	return DockerValidationResult{Valid: true, PlanHash: hash, StableID: stable, PrivateNetwork: private, RoutingNetwork: plan.Network.RoutingNetwork, Persistent: hasPersistent(plan.Volumes)}, nil
}

func validatePaths(plan DockerDeploymentPlan, p Policy) error {
	if p.DeploymentRoot == "" || !filepath.IsAbs(p.DeploymentRoot) || !filepath.IsAbs(plan.DeploymentDir) || !filepath.IsAbs(plan.ComposePath) {
		return fmt.Errorf("deployment paths must be absolute")
	}
	root := filepath.Clean(p.DeploymentRoot)
	dir := filepath.Clean(plan.DeploymentDir)
	if !within(root, dir) || filepath.Dir(plan.ComposePath) != dir {
		return fmt.Errorf("deployment path escapes policy root")
	}
	if filepath.Ext(plan.ComposePath) != ".yml" && filepath.Ext(plan.ComposePath) != ".yaml" {
		return fmt.Errorf("compose path extension is not approved")
	}
	return nil
}
func validateResources(r DockerResourcePolicy, p Policy) error {
	if r.MemoryMB <= 0 || r.MemoryMB > p.MaxMemoryMB || r.CPUs <= 0 || r.CPUs > p.MaxCPUs || r.PidsLimit <= 0 || r.PidsLimit > p.MaxPids || r.MaxLogBytes <= 0 || r.MaxLogBytes > p.MaxLogBytes || r.OperationTimeoutSec <= 0 || r.OperationTimeoutSec > p.MaxOperationTimeoutSec {
		return fmt.Errorf("resource limits exceed policy")
	}
	if !r.NoNewPrivileges {
		return fmt.Errorf("no-new-privileges is required")
	}
	return nil
}
func validateContainers(plan DockerDeploymentPlan, private, alias string) error {
	if err := validateContainer(plan.App, "app", plan.ProjectName+"-app", plan.AppImage, []string{private}, nil); err != nil {
		return err
	}
	// The dedicated daemon cannot join the production daemon's routing bridge.
	// Both services stay on the private network; a future host-level gateway
	// will publish an explicitly allocated loopback endpoint in Stage 4B.
	if err := validateContainer(plan.Web, "web", plan.ProjectName+"-web", plan.WebImage, []string{private}, []string{alias}); err != nil {
		return err
	}
	if len(plan.App.Mounts) != 2 || len(plan.Web.Mounts) != 0 {
		return fmt.Errorf("container volume topology is invalid")
	}
	if !hasMount(plan.App.Mounts, plan.ProjectName+"_storage", "/var/www/html/storage") || !hasMount(plan.App.Mounts, plan.ProjectName+"_bootstrap", "/var/www/html/bootstrap-cache") {
		return fmt.Errorf("application mounts are invalid")
	}
	return nil
}

func hasMount(mounts []DockerMount, volume, target string) bool {
	for _, m := range mounts {
		if m.VolumeName == volume && m.Target == target && !m.ReadOnly {
			return true
		}
	}
	return false
}
func validateContainer(c DockerContainerPolicy, service, name, image string, networks, aliases []string) error {
	if c.Service != service || c.Name != name || c.Image != image || !sameStrings(c.Networks, networks) || !sameStrings(c.Aliases, aliases) {
		return fmt.Errorf("container identity or network topology is invalid")
	}
	if c.Privileged || c.HostNetwork || c.HostPID || c.HostIPC || len(c.Capabilities) > 0 || len(c.PublishedPorts) > 0 || len(c.Command) > 0 || len(c.HostMounts) > 0 || len(c.DockerSocketMounts) > 0 {
		return fmt.Errorf("forbidden docker container settings")
	}
	if c.HealthCheck.Command == "" || c.HealthCheck.IntervalSeconds <= 0 || c.HealthCheck.TimeoutSeconds <= 0 || c.HealthCheck.Retries <= 0 {
		return fmt.Errorf("health check is incomplete")
	}
	if service == "app" && c.HealthCheck.Command != "php artisan about --only=environment >/dev/null" {
		return fmt.Errorf("app health check is not approved")
	}
	if service == "web" && c.HealthCheck.Command != "wget -qO- http://127.0.0.1/health >/dev/null" {
		return fmt.Errorf("web health check is not approved")
	}
	for _, m := range c.Mounts {
		if !validVolumeName(m.VolumeName) || !validTarget(m.Target) {
			return fmt.Errorf("unsafe container mount")
		}
	}
	return nil
}
func validateVolumes(plan DockerDeploymentPlan) error {
	expected := map[string]bool{plan.ProjectName + "_storage": false, plan.ProjectName + "_bootstrap": false}
	for _, v := range plan.Volumes {
		if !validVolumeName(v.Name) {
			return fmt.Errorf("unsafe volume name")
		}
		seen, ok := expected[v.Name]
		if !ok {
			return fmt.Errorf("unexpected volume")
		}
		if seen {
			return fmt.Errorf("duplicate volume")
		}
		expected[v.Name] = true
		for k, val := range v.Labels {
			if strings.ContainsAny(k+val, "\r\n") || k == "" {
				return fmt.Errorf("unsafe volume label")
			}
		}
	}
	for _, seen := range expected {
		if !seen {
			return fmt.Errorf("required volume missing")
		}
	}
	return nil
}
func validVolumeName(v string) bool {
	return v != "" && len(v) <= 128 && strings.HasPrefix(v, ProjectPrefix) && !strings.ContainsAny(v, "/\\")
}
func validTarget(v string) bool {
	return strings.HasPrefix(v, "/") && !strings.Contains(v, "..") && !strings.ContainsAny(v, "\r\n")
}
func validSlug(v string) bool {
	if len(v) < 2 || len(v) > 48 || v[0] == '-' || v[len(v)-1] == '-' {
		return false
	}
	for _, r := range v {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}
func immutableDigest(v string) bool {
	parts := strings.Split(v, "@sha256:")
	if len(parts) != 2 || parts[0] == "" || len(parts[1]) != 64 || strings.TrimSpace(v) != v {
		return false
	}
	for _, r := range parts[0] {
		if r <= ' ' || r == '\\' || r == '"' || r == '\'' {
			return false
		}
	}
	for _, r := range parts[1] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func hasPersistent(vs []DockerVolumePolicy) bool {
	for _, v := range vs {
		if v.Persistent {
			return true
		}
	}
	return false
}

func CanonicalPlanHash(plan DockerDeploymentPlan) (string, error) {
	b, e := json.Marshal(plan)
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// PlanInput is the narrow Host Executor-to-Docker Helper translation boundary.
// It contains only fields already validated by the Host Executor; callers
// cannot supply Compose, Docker API payloads or arbitrary resource names.
type PlanInput struct {
	SchoolSlug, ProjectName, ProjectPrefix   string
	AppImage, WebImage                       string
	PrivateNetwork, RoutingNetwork, WebAlias string
	DeploymentDir, ComposePath               string
	MemoryMB, CPUs, PidsLimit                int
}

func PlanFromInput(in PlanInput) (DockerDeploymentPlan, error) {
	p := DockerDeploymentPlan{
		Version: 1, SchoolSlug: in.SchoolSlug, ProjectName: in.ProjectName,
		ProjectPrefix: in.ProjectPrefix, AppImage: in.AppImage, WebImage: in.WebImage,
		Network:       DockerNetworkPolicy{PrivateNetwork: in.PrivateNetwork, PrivateInternal: true, RoutingNetwork: in.RoutingNetwork, WebAlias: in.WebAlias},
		Resources:     DockerResourcePolicy{MemoryMB: in.MemoryMB, CPUs: in.CPUs, PidsLimit: in.PidsLimit, MaxLogBytes: 1 << 20, OperationTimeoutSec: 120, NoNewPrivileges: true},
		DeploymentDir: in.DeploymentDir, ComposePath: in.ComposePath,
	}
	p.Volumes = []DockerVolumePolicy{{Name: in.ProjectName + "_storage", Persistent: true}, {Name: in.ProjectName + "_bootstrap", Persistent: false}}
	p.App = DockerContainerPolicy{Name: in.ProjectName + "-app", Service: "app", Image: in.AppImage, Networks: []string{in.PrivateNetwork}, Mounts: []DockerMount{{VolumeName: p.Volumes[0].Name, Target: "/var/www/html/storage"}, {VolumeName: p.Volumes[1].Name, Target: "/var/www/html/bootstrap-cache"}}, HealthCheck: DockerHealthCheck{Command: "php artisan about --only=environment >/dev/null", IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 5}}
	p.Web = DockerContainerPolicy{Name: in.ProjectName + "-web", Service: "web", Image: in.WebImage, Networks: []string{in.PrivateNetwork}, Aliases: []string{in.WebAlias}, HealthCheck: DockerHealthCheck{Command: "wget -qO- http://127.0.0.1/health >/dev/null", IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 5}}
	return p, nil
}
func DecodePlan(data []byte) (DockerDeploymentPlan, error) {
	if len(data) > maxJSONBytes {
		return DockerDeploymentPlan{}, fmt.Errorf("plan payload too large")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var p DockerDeploymentPlan
	if e := dec.Decode(&p); e != nil {
		return p, e
	}
	var extra any
	if e := dec.Decode(&extra); e != io.EOF {
		return DockerDeploymentPlan{}, fmt.Errorf("trailing JSON")
	}
	return p, nil
}
