package provision

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/techknights/educraft360-central/provisioner/internal/central"
	"github.com/techknights/educraft360-central/provisioner/internal/security"
)

type Plan struct {
	JobID, DeploymentSlug, Directory, ProjectName, DatabaseName, DatabaseUser, Domain, AppImage, WebImage string
	Operations                                                                                            []string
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
	if err := security.Slug(job.DeploymentSlug); err != nil {
		return Plan{}, err
	}
	if err := security.Domain(job.Domain, allowedDomains); err != nil {
		return Plan{}, err
	}
	if job.DeploymentTarget != "vps" {
		return Plan{}, fmt.Errorf("unsupported deployment target %q", job.DeploymentTarget)
	}
	if !strings.Contains(job.AppImage, "@sha256:") || !strings.Contains(job.WebImage, "@sha256:") {
		return Plan{}, fmt.Errorf("approved immutable image digests are required")
	}
	dir := filepath.Join(root, job.DeploymentSlug)
	project := "educraft-" + job.DeploymentSlug
	database := "educraft_" + job.DeploymentSlug
	user := "school_" + job.DeploymentSlug
	return Plan{JobID: job.JobID, DeploymentSlug: job.DeploymentSlug, Directory: dir, ProjectName: project, DatabaseName: database, DatabaseUser: user, Domain: job.Domain, AppImage: job.AppImage, WebImage: job.WebImage, Operations: []string{"validate deployment and conflicts", "create isolated directory and persistent mounts", "generate compose and application configuration", "prepare dedicated database credentials", "start approved compose project", "validate and activate reverse proxy", "run health checks"}}, nil
}
