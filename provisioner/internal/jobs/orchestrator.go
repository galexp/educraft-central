package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/techknights/educraft360-central/provisioner/internal/central"
	"github.com/techknights/educraft360-central/provisioner/internal/infra"
	"github.com/techknights/educraft360-central/provisioner/internal/provision"
)

type AdapterSet struct {
	Filesystem   infra.Filesystem
	Database     infra.Database
	Docker       infra.Docker
	Proxy        infra.Proxy
	Certificates infra.Certificates
	Health       infra.Health
	Preflight    infra.CoexistencePreflight
}
type Orchestrator struct {
	Central  *central.Client
	Adapters AdapterSet
	Locks    *DeploymentLocks
}
type DeploymentLocks struct {
	mu   sync.Mutex
	held map[string]*sync.Mutex
}

func NewDeploymentLocks() *DeploymentLocks { return &DeploymentLocks{held: map[string]*sync.Mutex{}} }
func (l *DeploymentLocks) Lock(key string) func() {
	l.mu.Lock()
	m := l.held[key]
	if m == nil {
		m = &sync.Mutex{}
		l.held[key] = m
	}
	l.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (o *Orchestrator) Execute(ctx context.Context, job *central.Job, plan provision.Plan) error {
	if o.Central == nil {
		return fmt.Errorf("central client is not configured")
	}
	if o.Locks == nil {
		o.Locks = NewDeploymentLocks()
	}
	unlock := o.Locks.Lock(plan.Directory)
	defer unlock()
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	lost := make(chan struct{})
	var lostOnce sync.Once
	go func() {
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-workCtx.Done():
				return
			case <-ticker.C:
				if err := o.Central.Heartbeat(workCtx, job); err != nil {
					lostOnce.Do(func() { close(lost); cancel() })
					return
				}
			}
		}
	}()
	if o.Adapters.Filesystem == nil || o.Adapters.Database == nil || o.Adapters.Docker == nil || o.Adapters.Proxy == nil || o.Adapters.Certificates == nil || o.Adapters.Health == nil || o.Adapters.Preflight == nil {
		return fmt.Errorf("all infrastructure adapters must be configured")
	}
	strictDocker, ok := o.Adapters.Docker.(infra.StrictDocker)
	if !ok {
		return fmt.Errorf("docker adapter does not implement strict deployment validation")
	}
	if err := strictDocker.ValidateSpec(plan.Spec); err != nil {
		return err
	}
	if err := o.Adapters.Preflight.Check(workCtx); err != nil {
		return fmt.Errorf("production coexistence preflight failed: %w", err)
	}
	checkpoint := func(step, msg string) error {
		select {
		case <-lost:
			return fmt.Errorf("central lease lost")
		default:
		}
		if err := o.Central.Heartbeat(workCtx, job); err != nil {
			return err
		}
		return o.Central.Step(workCtx, job, step, "succeeded", msg)
	}
	if err := checkpoint("validated", "deployment validated"); err != nil {
		return err
	}
	if err := o.Adapters.Filesystem.Prepare(workCtx, plan.DeploymentSlug); err != nil {
		return err
	}
	envPath := filepath.Join(plan.Directory, ".env")
	existing, readErr := o.Adapters.Filesystem.Read(workCtx, envPath)
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	var env []byte
	if readErr == nil {
		if !strings.Contains(string(existing), "APP_KEY=") || !strings.Contains(string(existing), "DB_CREDENTIAL_REF=") {
			return fmt.Errorf("existing environment is incomplete")
		}
		env = existing
	} else {
		secureDB, ok := o.Adapters.Database.(infra.CredentialDatabase)
		if !ok {
			return fmt.Errorf("database adapter must provide opaque credential references")
		}
		result, err := secureDB.PrepareDatabaseReference(workCtx, plan.DeploymentSlug, plan.JobID, plan.DatabaseName, plan.DatabaseUser, plan.DeploymentPlanHash)
		if err != nil {
			return err
		}
		if result.CredentialRef == "" || result.State != "completed" || result.DeploymentID != plan.JobID {
			return fmt.Errorf("database credential handoff is incomplete")
		}
		appKey, err := infra.GenerateAppKey()
		if err != nil {
			return err
		}
		env = infra.RenderCredentialRefEnv(appKey, result.CredentialRef)
		if err = o.Adapters.Filesystem.WriteAtomic(workCtx, envPath, env, 0600); err != nil {
			return err
		}
	}
	if err := checkpoint("database_prepared", "database and environment prepared"); err != nil {
		return err
	}
	compose, err := renderCompose(plan)
	if err != nil {
		return err
	}
	if err = o.Adapters.Filesystem.WriteAtomic(workCtx, plan.ComposePath, compose, 0640); err != nil {
		return err
	}
	if err = checkpoint("configuration_generated", "compose configuration generated"); err != nil {
		return err
	}
	if err = strictDocker.ReconcileCompose(workCtx, plan.Spec, compose); err != nil {
		return err
	}
	if err = strictDocker.Healthy(workCtx, plan.Spec); err != nil {
		return err
	}
	if err = checkpoint("containers_started", "containers started"); err != nil {
		return err
	}
	certs, ok := o.Adapters.Certificates.(infra.CertificatePaths)
	if !ok {
		return fmt.Errorf("certificate adapter must provide certificate paths before HTTPS activation")
	}
	if err = o.Adapters.Certificates.Ensure(workCtx, plan.Domain); err != nil {
		return err
	}
	certFile, keyFile, err := certs.Paths(plan.Domain)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(certFile) || !filepath.IsAbs(keyFile) || strings.Contains(certFile, "..") || strings.Contains(keyFile, "..") {
		return fmt.Errorf("certificate adapter returned unsafe paths")
	}
	for _, path := range []string{certFile, keyFile} {
		info, statErr := os.Lstat(path)
		if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("certificate adapter returned unavailable certificate file")
		}
	}
	proxyConfig, err := infra.BuildSchoolNginxConfig(plan.Domain, certFile, keyFile, plan.WebAlias)
	if err != nil {
		return err
	}
	if err = o.Adapters.Proxy.Validate(workCtx, proxyConfig); err != nil {
		return err
	}
	if err = o.Adapters.Proxy.Activate(workCtx, plan.DeploymentSlug, proxyConfig); err != nil {
		return err
	}
	if err = checkpoint("routing_configured", "proxy configured"); err != nil {
		return err
	}
	if err = o.Adapters.Health.Check(workCtx, plan.Domain); err != nil {
		return err
	}
	if err = checkpoint("health_verified", "health checks passed"); err != nil {
		return err
	}
	return o.Central.Complete(workCtx, job)
}
func renderCompose(plan provision.Plan) ([]byte, error) {
	return infra.RenderCompose(plan.Spec)
}
