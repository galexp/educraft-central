package provision

import (
	"github.com/techknights/educraft360-central/provisioner/internal/central"
	"strings"
	"testing"
)

func TestBuildPlanIsolationAndExactImages(t *testing.T) {
	job := central.Job{JobID: "j", DeploymentSlug: "alpha", Domain: "https://alpha.example.com", DeploymentTarget: "vps", AppImage: "registry/app@sha256:" + strings.Repeat("a", 64), WebImage: "registry/web@sha256:" + strings.Repeat("b", 64)}
	p, err := BuildPlanWithOptions(job, PlanOptions{DeploymentRoot: "/srv/schools", AllowedDomains: []string{"example.com"}, AllowedAppImages: []string{job.AppImage}, AllowedWebImages: []string{job.WebImage}})
	if err != nil {
		t.Fatal(err)
	}
	if p.ProjectName != "educraft-school-alpha" || p.RoutingNetwork != "educraft360-school-routing" || p.PrivateNetwork != "educraft-school-alpha_private" {
		t.Fatalf("unexpected plan: %+v", p)
	}
	if _, err = BuildPlanWithOptions(job, PlanOptions{DeploymentRoot: "/srv/schools", AllowedDomains: []string{"example.com"}, AllowedAppImages: []string{"other"}, AllowedWebImages: []string{job.WebImage}}); err == nil {
		t.Fatal("unapproved image accepted")
	}
}

func TestBuildPlanFailsClosedWhenImageAllowlistsAreEmpty(t *testing.T) {
	job := central.Job{JobID: "j", DeploymentSlug: "alpha", Domain: "https://alpha.example.com", DeploymentTarget: "vps", AppImage: "registry/app@sha256:" + strings.Repeat("a", 64), WebImage: "registry/web@sha256:" + strings.Repeat("b", 64)}
	if _, err := BuildPlanWithOptions(job, PlanOptions{DeploymentRoot: "/srv/schools", AllowedDomains: []string{"example.com"}}); err == nil {
		t.Fatal("empty image allowlists must reject production plans")
	}
	if _, err := BuildLocalPlan(job, "/srv/schools", []string{"example.com"}); err != nil {
		t.Fatalf("explicit local planning mode rejected: %v", err)
	}
}
