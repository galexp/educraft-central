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
	Config config.Config
	locks  sync.Map
	idem   sync.Map
}
type cachedResult struct{ plan DeploymentPlan }

func (e *Executor) Validate(req DeploymentRequest) (DeploymentPlan, error) {
	if err := e.Config.Validate(); err != nil {
		return DeploymentPlan{}, fmt.Errorf("executor security configuration invalid: %w", err)
	}
	if err := validateRequest(req, e.Config); err != nil {
		return DeploymentPlan{}, err
	}
	if prior, ok := e.idem.Load(req.IdempotencyKey); ok {
		p := prior.(cachedResult).plan
		if p.RequestID != req.RequestID || p.ProjectName != req.ProjectName {
			return DeploymentPlan{}, fmt.Errorf("idempotency key was reused for a different request")
		}
		return p, nil
	}
	mutex := e.lockFor(req.ProjectName)
	mutex.Lock()
	defer mutex.Unlock()
	if prior, ok := e.idem.Load(req.IdempotencyKey); ok {
		return prior.(cachedResult).plan, nil
	}
	p := DeploymentPlan{RequestID: req.RequestID, IdempotencyKey: req.IdempotencyKey, ProjectName: req.ProjectName, PrivateNetwork: req.ProjectName + "_private", WebAlias: req.ProjectName + "-web", DeploymentDir: req.DeploymentDir, ComposePath: req.ComposePath, AppImage: req.AppImage, WebImage: req.WebImage, RoutingNetwork: req.RoutingNetwork, MemoryMB: req.MemoryMB, CPUs: req.CPUs, DryRun: true, ValidatedAt: time.Now().UTC()}
	e.idem.Store(req.IdempotencyKey, cachedResult{plan: p})
	return p, nil
}

func (e *Executor) lockFor(project string) *sync.Mutex {
	v, _ := e.locks.LoadOrStore(project, &sync.Mutex{})
	return v.(*sync.Mutex)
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
