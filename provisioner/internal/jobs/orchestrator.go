package jobs

import (
	"context"
	"fmt"
	"net/url"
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
	certs, ok := o.Adapters.Certificates.(infra.CertificateVerifier)
	if !ok {
		return fmt.Errorf("certificate adapter must provide host-side certificate verification before HTTPS activation")
	}
	schoolURL, parseErr := url.Parse(plan.Domain)
	if parseErr != nil || schoolURL.Scheme != "https" || schoolURL.Hostname() == "" || schoolURL.Port() != "" {
		return fmt.Errorf("invalid school HTTPS URL for certificate issuance")
	}
	schoolHost := schoolURL.Hostname()
	if err = certs.Ensure(workCtx, schoolHost); err != nil {
		return err
	}
	certFile, keyFile, err := certs.Paths(schoolHost)
	if err != nil {
		return err
	}
	// Never accept arbitrary filesystem paths from a remote certificate adapter.
	// The Nginx container sees the fixed LetsEncrypt mount at this location.
	base := filepath.Join("/etc/letsencrypt/live", schoolHost)
	if certFile != filepath.Join(base, "fullchain.pem") || keyFile != filepath.Join(base, "privkey.pem") {
		return fmt.Errorf("certificate adapter returned unexpected nginx certificate paths")
	}
	if err = certs.Verify(workCtx, schoolHost, certFile, keyFile); err != nil {
		return fmt.Errorf("host-side certificate verification failed: %w", err)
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
	// Once a route is activated, every subsequent failure must attempt to
	// restore the previous route. A lost Central lease is not a reason to
	// leave an unverified HTTPS configuration published.
	rollbackRoute := func(cause error) error {
		rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer rollbackCancel()
		if rollbackErr := o.Adapters.Proxy.Rollback(rollbackCtx, plan.DeploymentSlug); rollbackErr != nil {
			return fmt.Errorf("HTTPS activation failed: %w; proxy rollback failed: %v", cause, rollbackErr)
		}
		return fmt.Errorf("HTTPS activation failed and proxy configuration rolled back: %w", cause)
	}
	if err = checkpoint("routing_configured", "proxy configured"); err != nil {
		return rollbackRoute(err)
	}
	if err = o.Adapters.Health.Check(workCtx, plan.Domain); err != nil {
		return rollbackRoute(err)
	}
	if err = checkpoint("health_verified", "health checks passed"); err != nil {
		return rollbackRoute(err)
	}
	if err = o.Central.Complete(workCtx, job); err != nil {
		return rollbackRoute(err)
	}
	return nil
}
func renderCompose(plan provision.Plan) ([]byte, error) {
	return infra.RenderCompose(plan.Spec)
}
