package jobs

import (
	"context"
	"log"
	"time"

	"github.com/techknights/educraft360-central/provisioner/internal/central"
	"github.com/techknights/educraft360-central/provisioner/internal/provision"
)

type Worker struct {
	Central          *central.Client
	Executor         provision.Executor
	Root             string
	AllowedDomains   []string
	AllowedAppImages []string
	AllowedWebImages []string
	ProjectPrefix    string
	RoutingNetwork   string
	PollInterval     time.Duration
	Logger           *log.Logger
	Orchestrator     *Orchestrator
}

func (w Worker) Run(ctx context.Context) error {
	if w.Logger == nil {
		w.Logger = log.Default()
	}
	ticker := time.NewTicker(w.PollInterval)
	defer ticker.Stop()
	for {
		if err := w.poll(ctx); err != nil {
			w.Logger.Printf("provisioning poll failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
func (w Worker) poll(ctx context.Context) error {
	job, err := w.Central.Claim(ctx)
	if err != nil || job == nil {
		return err
	}
	plan, err := provision.BuildPlanWithOptions(*job, provision.PlanOptions{AllowedDomains: w.AllowedDomains, AllowedAppImages: w.AllowedAppImages, AllowedWebImages: w.AllowedWebImages, DeploymentRoot: w.Root, ProjectPrefix: w.ProjectPrefix, RoutingNetwork: w.RoutingNetwork})
	if err != nil {
		_ = w.Central.Fail(ctx, job, "VALIDATION_FAILED", err.Error())
		return err
	}
	if w.Orchestrator != nil {
		if err := w.Orchestrator.Execute(ctx, job, plan); err != nil {
			_ = w.Central.Fail(ctx, job, "PROVISIONING_FAILED", err.Error())
			return err
		}
		return nil
	}
	if err = w.Central.Step(ctx, job, "validated", "succeeded", "deployment validated"); err != nil {
		return err
	}
	heartbeatCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go w.heartbeat(heartbeatCtx, job)
	if err = w.Executor.Execute(plan); err != nil {
		_ = w.Central.Fail(ctx, job, "PROVISIONING_FAILED", err.Error())
		return err
	}
	if err = w.Central.Step(ctx, job, "health_verified", "succeeded", "dry-run plan completed"); err != nil {
		return err
	}
	return w.Central.Complete(ctx, job)
}
func (w Worker) heartbeat(ctx context.Context, job *central.Job) {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.Central.Heartbeat(ctx, job); err != nil {
				w.Logger.Printf("lease heartbeat failed for %s: %v", job.JobID, err)
				return
			}
		}
	}
}
