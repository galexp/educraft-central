package provision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/techknights/educraft360-central/provisioner/internal/central"
	"github.com/techknights/educraft360-central/provisioner/internal/infra"
	"github.com/techknights/educraft360-central/provisioner/internal/security"
)

type Plan struct {
	JobID, DeploymentSlug, Directory, ProjectName, DatabaseName, DatabaseUser, Domain, AppImage, WebImage string
	PrivateNetwork, RoutingNetwork, WebAlias, StoragePath, BootstrapPath, EnvPath, ComposePath            string
	Operations                                                                                            []string
	Spec                                                                                                  infra.DeploymentSpec
	DeploymentPlanHash                                                                                    string
}
type PlanOptions struct {
	AllowedDomains, AllowedAppImages, AllowedWebImages []string
	DeploymentRoot, ProjectPrefix, RoutingNetwork      string
	AllowUnlistedImages                                bool
}
type Executor interface{ Execute(Plan) error }
type DryRunExecutor struct{ Plans chan<- Plan }

func (e DryRunExecutor) Execute(plan Plan) error {
	if e.Plans != nil {
		e.Plans <- plan
	}
	return nil
}

type UnsupportedExecutor struct{}

func (UnsupportedExecutor) Execute(Plan) error {
	return fmt.Errorf("apply mode has no infrastructure adapter configured")
}

func BuildPlan(job central.Job, root string, allowedDomains []string) (Plan, error) {
	return BuildPlanWithOptions(job, PlanOptions{AllowedDomains: allowedDomains, DeploymentRoot: root, ProjectPrefix: "educraft-school-", RoutingNetwork: "educraft360-school-routing"})
}
func BuildPlanWithOptions(job central.Job, options PlanOptions) (Plan, error) {
	if err := security.Slug(job.DeploymentSlug); err != nil {
		return Plan{}, err
	}
	if err := security.Domain(job.Domain, options.AllowedDomains); err != nil {
		return Plan{}, err
	}
	if job.DeploymentTarget != "vps" {
		return Plan{}, fmt.Errorf("unsupported deployment target %q", job.DeploymentTarget)
	}
	if !options.AllowUnlistedImages && (!approvedImage(job.AppImage, options.AllowedAppImages) || !approvedImage(job.WebImage, options.AllowedWebImages)) {
		return Plan{}, fmt.Errorf("approved immutable image digests are required")
	}
	root := options.DeploymentRoot
	if root == "" {
		return Plan{}, fmt.Errorf("deployment root is required")
	}
	if !filepath.IsAbs(root) {
		return Plan{}, fmt.Errorf("deployment root must be absolute")
	}
	if info, err := os.Lstat(root); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return Plan{}, fmt.Errorf("deployment root cannot be a symlink")
	}
	prefix := options.ProjectPrefix
	if prefix == "" {
		prefix = "educraft-school-"
	}
	if !strings.HasSuffix(prefix, "-") {
		prefix += "-"
	}
	project := prefix + job.DeploymentSlug
	routing := options.RoutingNetwork
	if routing == "" {
		routing = "educraft360-school-routing"
	}
	if routing == "educraft-docker_app-network" {
		return Plan{}, fmt.Errorf("production application network is not an approved school routing network")
	}
	dir := filepath.Join(root, job.DeploymentSlug)
	if rel, err := filepath.Rel(root, dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return Plan{}, fmt.Errorf("deployment path escapes root")
	}
	database := "educraft_" + job.DeploymentSlug
	user := "school_" + job.DeploymentSlug
	spec := infra.DeploymentSpec{ProjectName: project, ProjectPrefix: prefix, AppImage: job.AppImage, WebImage: job.WebImage, PrivateNetwork: project + "_private", RoutingNetwork: routing, WebAlias: project + "-web", DeploymentRoot: root, DeploymentDir: dir, ComposePath: filepath.Join(dir, "compose.yml"), StoragePath: filepath.Join(dir, "storage"), BootstrapPath: filepath.Join(dir, "bootstrap-cache"), Domain: job.Domain, AppHealthCheck: "php artisan about --only=environment >/dev/null", WebHealthCheck: "wget -qO- http://127.0.0.1/health >/dev/null", MemoryMB: 512, CPUs: 1}
	if err := infra.ValidateDeploymentSpec(spec); err != nil {
		return Plan{}, err
	}
	b, _ := json.Marshal(spec)
	digest := sha256.Sum256(b)
	return Plan{JobID: job.JobID, DeploymentSlug: job.DeploymentSlug, Directory: dir, ProjectName: project, DatabaseName: database, DatabaseUser: user, Domain: job.Domain, AppImage: job.AppImage, WebImage: job.WebImage, PrivateNetwork: project + "_private", RoutingNetwork: routing, WebAlias: project + "-web", StoragePath: filepath.Join(dir, "storage"), BootstrapPath: filepath.Join(dir, "bootstrap-cache"), EnvPath: filepath.Join(dir, ".env"), ComposePath: filepath.Join(dir, "compose.yml"), Spec: spec, DeploymentPlanHash: hex.EncodeToString(digest[:]), Operations: []string{"validate deployment and conflicts", "create isolated directory and persistent mounts", "generate school-specific configuration and secrets", "start approved compose project", "validate and activate reverse proxy", "run health checks"}}, nil
}
func approvedImage(value string, allowed []string) bool {
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n\t ") {
		return false
	}
	if !strings.Contains(value, "@sha256:") {
		return false
	}
	parts := strings.Split(value, "@sha256:")
	if len(parts) != 2 || len(parts[1]) != 64 {
		return false
	}
	for _, r := range parts[1] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}
func BuildLocalPlan(job central.Job, root string, allowedDomains []string) (Plan, error) {
	return BuildPlanWithOptions(job, PlanOptions{AllowedDomains: allowedDomains, DeploymentRoot: root, ProjectPrefix: "educraft-school-", RoutingNetwork: "educraft360-school-routing", AllowUnlistedImages: true})
}
