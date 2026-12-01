package jobs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"text/template"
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
	if o.Adapters.Filesystem == nil || o.Adapters.Database == nil || o.Adapters.Docker == nil || o.Adapters.Proxy == nil || o.Adapters.Certificates == nil || o.Adapters.Health == nil {
		return fmt.Errorf("all infrastructure adapters must be configured")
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
		if !strings.Contains(string(existing), "APP_KEY=") || !strings.Contains(string(existing), "DB_PASSWORD=") {
			return fmt.Errorf("existing environment is incomplete")
		}
		env = existing
	} else {
		password, err := o.Adapters.Database.PrepareDatabase(workCtx, plan.DatabaseName, plan.DatabaseUser)
		if err != nil {
			return err
		}
		appKey, err := infra.GenerateAppKey()
		if err != nil {
			return err
		}
		env = infra.RenderEnv(appKey, plan.DatabaseName, plan.DatabaseUser, password)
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
	if err = o.Adapters.Filesystem.WriteAtomic(workCtx, filepath.Join(plan.Directory, "compose.yml"), compose, 0640); err != nil {
		return err
	}
	if err = checkpoint("configuration_generated", "compose configuration generated"); err != nil {
		return err
	}
	if err = o.Adapters.Docker.ReconcileCompose(workCtx, plan.ProjectName, compose); err != nil {
		return err
	}
	if err = o.Adapters.Docker.Healthy(workCtx, plan.ProjectName); err != nil {
		return err
	}
	if err = checkpoint("containers_started", "containers started"); err != nil {
		return err
	}
	proxyConfig := []byte(fmt.Sprintf("server { listen 443 ssl; server_name %s; location / { proxy_pass http://%s-web:80; } location ~ \\.php$ { return 404; } }\n", plan.Domain, plan.ProjectName))
	if err = o.Adapters.Proxy.Validate(workCtx, proxyConfig); err != nil {
		return err
	}
	if err = o.Adapters.Proxy.Activate(workCtx, plan.DeploymentSlug, proxyConfig); err != nil {
		return err
	}
	if err = checkpoint("routing_configured", "proxy configured"); err != nil {
		return err
	}
	if err = o.Adapters.Certificates.Ensure(workCtx, plan.Domain); err != nil {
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
	t, err := template.New("compose").Parse(provision.ComposeTemplate)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err = t.Execute(&b, map[string]string{"AppImage": plan.AppImage, "WebImage": plan.WebImage, "ProjectName": plan.ProjectName}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
