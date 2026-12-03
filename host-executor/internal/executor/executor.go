package executor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/config"
)

const ProjectPrefix = "educraft-school-"

type DeploymentRequest struct {
	RequestID      string `json:"request_id"`
	IdempotencyKey string `json:"idempotency_key"`
	Operation      string `json:"operation"`
	ProjectName    string `json:"project_name"`
	DeploymentSlug string `json:"deployment_slug"`
	AppImage       string `json:"app_image"`
	WebImage       string `json:"web_image"`
	RoutingNetwork string `json:"routing_network"`
	DeploymentRoot string `json:"deployment_root"`
	DeploymentDir  string `json:"deployment_dir"`
	ComposePath    string `json:"compose_path"`
	StoragePath    string `json:"storage_path"`
	BootstrapPath  string `json:"bootstrap_path"`
	MemoryMB       int    `json:"memory_mb"`
	CPUs           int    `json:"cpus"`
}

type DeploymentPlan struct {
	RequestID      string    `json:"request_id"`
	IdempotencyKey string    `json:"idempotency_key"`
	ProjectName    string    `json:"project_name"`
	PrivateNetwork string    `json:"private_network"`
	WebAlias       string    `json:"web_alias"`
	DeploymentDir  string    `json:"deployment_dir"`
	ComposePath    string    `json:"compose_path"`
	AppImage       string    `json:"app_image"`
	WebImage       string    `json:"web_image"`
	RoutingNetwork string    `json:"routing_network"`
	MemoryMB       int       `json:"memory_mb"`
	CPUs           int       `json:"cpus"`
	DryRun         bool      `json:"dry_run"`
	ValidatedAt    time.Time `json:"validated_at"`
}

type Executor struct {
	Config      config.Config
	store       *operationStore
	storeOnce   sync.Once
	admissionMu sync.Mutex
	active      int
	rate        map[uint32][]time.Time
}

func (e *Executor) Validate(req DeploymentRequest) (DeploymentPlan, error) {
	return e.validate(req, "")
}
func (e *Executor) validate(req DeploymentRequest, nonce string) (DeploymentPlan, error) {
	if err := e.Config.Validate(); err != nil {
		return DeploymentPlan{}, fmt.Errorf("executor security configuration invalid: %w", err)
	}
	if err := validateRequest(req, e.Config); err != nil {
		return DeploymentPlan{}, err
	}
	release, err := e.admit(req.ProjectName)
	if err != nil {
		return DeploymentPlan{}, err
	}
	defer release()
	hash, err := canonicalPlanHash(req)
	if err != nil {
		return DeploymentPlan{}, err
	}
	store := e.ensureStore()
	record, err := store.Begin(req, hash, nonce)
	if err != nil {
		return DeploymentPlan{}, err
	}
	if record.State == StateRecovered {
		_ = store.Update(req.IdempotencyKey, StateReceived, "retry after restart recovery")
	}
	if record.Plan.RequestID != "" && nonce == "" {
		return record.Plan, nil
	}
	p := DeploymentPlan{RequestID: req.RequestID, IdempotencyKey: req.IdempotencyKey, ProjectName: req.ProjectName, PrivateNetwork: req.ProjectName + "_private", WebAlias: req.ProjectName + "-web", DeploymentDir: req.DeploymentDir, ComposePath: req.ComposePath, AppImage: req.AppImage, WebImage: req.WebImage, RoutingNetwork: req.RoutingNetwork, MemoryMB: req.MemoryMB, CPUs: req.CPUs, DryRun: true, ValidatedAt: time.Now().UTC()}
	if err := store.UpdatePlan(req.IdempotencyKey, p); err != nil {
		return DeploymentPlan{}, err
	}
	if err := store.Update(req.IdempotencyKey, StateValidated, ""); err != nil {
		return DeploymentPlan{}, err
	}
	return p, nil
}

func (e *Executor) ensureStore() *operationStore {
	e.storeOnce.Do(func() { e.store = newStore(e.Config.StatePath, e.Config.AuditLogPath); _ = e.store.Recover() })
	return e.store
}
func (e *Executor) Recover() error { return e.ensureStore().Recover() }

// RecordExecution binds the downstream Docker outcome to the Host Executor's
// durable operation record. It is intentionally callable only inside this
// trusted package boundary; callers cannot mark an operation successful
// without first passing Validate.
func (e *Executor) RecordExecution(idempotencyKey string, state OperationState, message string) error {
	return e.ensureStore().Update(idempotencyKey, state, message)
}
func (e *Executor) admit(school string) (func(), error) {
	e.admissionMu.Lock()
	defer e.admissionMu.Unlock()
	max := e.Config.MaxConcurrentOperations
	if max <= 0 {
		max = 4
	}
	if e.active >= max {
		return nil, fmt.Errorf("operation admission limit reached")
	}
	if e.rate == nil {
		e.rate = map[uint32][]time.Time{}
	}
	now := time.Now()
	uid := uint32(os.Getuid())
	recent := e.rate[uid]
	cut := now.Add(-time.Minute)
	j := 0
	for _, t := range recent {
		if t.After(cut) {
			recent[j] = t
			j++
		}
	}
	recent = recent[:j]
	limit := e.Config.MaxRequestsPerMinute
	if limit <= 0 {
		limit = 60
	}
	if len(recent) >= limit {
		return nil, fmt.Errorf("request rate limit exceeded")
	}
	e.rate[uid] = append(recent, now)
	e.active++
	return func() { e.admissionMu.Lock(); e.active--; e.admissionMu.Unlock() }, nil
}

func validateRequest(r DeploymentRequest, c config.Config) error {
	if !safeIdentifier(r.RequestID) {
		return fmt.Errorf("valid request_id is required")
	}
	if !safeIdentifier(r.IdempotencyKey) {
		return fmt.Errorf("valid idempotency_key is required")
	}
	if r.Operation != "validate_deployment" {
		return fmt.Errorf("operation is not allowed")
	}
	if !strings.HasPrefix(r.ProjectName, ProjectPrefix) || slug(strings.TrimPrefix(r.ProjectName, ProjectPrefix)) == "" || r.DeploymentSlug != strings.TrimPrefix(r.ProjectName, ProjectPrefix) {
		return fmt.Errorf("project identity is invalid")
	}
	if !imageAllowed(r.AppImage, c.AppImages) || !imageAllowed(r.WebImage, c.WebImages) {
		return fmt.Errorf("image is not approved")
	}
	if r.RoutingNetwork != c.RoutingNetwork || r.RoutingNetwork == "educraft-docker_app-network" {
		return fmt.Errorf("routing network is not approved")
	}
	if r.MemoryMB <= 0 || r.MemoryMB > c.MaxMemoryMB || r.CPUs <= 0 || r.CPUs > c.MaxCPUs {
		return fmt.Errorf("resource limits are outside policy")
	}
	root, err := canonicalExisting(c.DeploymentRoot)
	if err != nil {
		return fmt.Errorf("deployment root unavailable: %w", err)
	}
	if err := owned(root); err != nil {
		return err
	}
	for _, p := range []string{r.DeploymentDir, filepath.Dir(r.ComposePath), r.StoragePath, r.BootstrapPath} {
		canonical, err := canonicalExisting(p)
		if err != nil {
			return fmt.Errorf("unsafe deployment path: %w", err)
		}
		if !within(root, canonical) {
			return fmt.Errorf("deployment path escapes trusted root")
		}
		if err := owned(canonical); err != nil {
			return err
		}
	}
	if filepath.Dir(r.ComposePath) != filepath.Clean(r.DeploymentDir) || filepath.Ext(r.ComposePath) != ".yml" && filepath.Ext(r.ComposePath) != ".yaml" {
		return fmt.Errorf("compose path is invalid")
	}
	return nil
}

func slug(v string) string {
	if len(v) < 2 || len(v) > 48 || v[0] == '-' || v[len(v)-1] == '-' {
		return ""
	}
	for _, r := range v {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return ""
		}
	}
	return v
}
func imageAllowed(v string, set map[string]bool) bool {
	if strings.TrimSpace(v) != v || !strings.Contains(v, "@sha256:") {
		return false
	}
	p := strings.Split(v, "@sha256:")
	if len(p) != 2 || p[0] == "" || len(p[1]) != 64 || len(set) == 0 || !set[v] {
		return false
	}
	for _, r := range p[1] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}
func canonicalExisting(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path must be absolute")
	}
	cur := filepath.Clean(path)
	for {
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("symlink path component")
			}
			out, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			return filepath.Abs(out)
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("no existing parent")
		}
		cur = parent
	}
}
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
func owned(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("deployment path is not owned by executor")
	}
	return nil
}

func safeIdentifier(value string) bool {
	if len(value) < 1 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("._:-", r)) {
			return false
		}
	}
	return true
}
