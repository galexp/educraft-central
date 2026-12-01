package inspect

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}
type OSRunner struct{}

func (OSRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

type Result struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}
type Report struct {
	Mode    string   `json:"mode"`
	Results []Result `json:"results"`
	Ready   bool     `json:"ready"`
}
type Options struct {
	DeploymentRoot       string
	SharedNetwork        string
	NginxContainer       string
	NginxConfigPath      string
	NginxSchoolConfigDir string
	MySQLContainer       string
	RedisContainer       string
	CertDirectory        string
	Runner               CommandRunner
}

func Run(ctx context.Context, mode string, o Options) Report {
	if o.Runner == nil {
		o.Runner = OSRunner{}
	}
	report := Report{Mode: mode}
	add := func(name string, ok bool, detail string) {
		report.Results = append(report.Results, Result{Name: name, OK: ok, Detail: detail})
	}
	for _, key := range []string{"CENTRAL_API_URL", "PROVISIONER_ID", "PROVISIONER_SECRET", "PROVISIONER_ALLOWED_APP_IMAGES", "PROVISIONER_ALLOWED_WEB_IMAGES"} {
		configured := strings.TrimSpace(os.Getenv(key)) != ""
		detail := "not configured"
		if configured {
			detail = "configured (value redacted)"
		}
		add("env."+key, configured, detail)
	}
	add("env.PROVISIONER_DRY_RUN", os.Getenv("PROVISIONER_DRY_RUN") == "true", "must be true for initial deployment")
	add("env.PROVISIONER_APPLY_ENABLED", os.Getenv("PROVISIONER_APPLY_ENABLED") != "true", "apply mode is disabled")
	if o.DeploymentRoot == "" {
		add("deployment-root", false, "not configured")
	} else {
		info, err := os.Stat(o.DeploymentRoot)
		add("deployment-root", err == nil && info.IsDir(), o.DeploymentRoot)
	}
	if out, err := o.Runner.Run(ctx, "docker", "version", "--format", "{{.Server.Version}}"); err != nil {
		add("docker-access", false, "Docker unavailable or inaccessible")
	} else {
		add("docker-access", true, strings.TrimSpace(string(out)))
	}
	if o.SharedNetwork != "" {
		out, err := o.Runner.Run(ctx, "docker", "network", "inspect", o.SharedNetwork, "--format", "{{.Name}}")
		add("shared-network", err == nil, strings.TrimSpace(string(out)))
	} else {
		add("shared-network", false, "network name not configured")
	}
	if o.NginxContainer != "" {
		out, err := o.Runner.Run(ctx, "docker", "inspect", o.NginxContainer, "--format", "{{json .Mounts}}")
		add("nginx-container", err == nil, redact(string(out)))
	} else {
		add("nginx-container", false, "container name not configured")
	}
	for name, container := range map[string]string{"mysql": o.MySQLContainer, "redis": o.RedisContainer} {
		if container == "" {
			add(name+"-container", false, "container name not configured")
			continue
		}
		out, err := o.Runner.Run(ctx, "docker", "inspect", container, "--format", "{{.Name}}")
		add(name+"-container", err == nil, strings.TrimSpace(string(out)))
	}
	if o.NginxConfigPath != "" {
		_, err := os.Stat(o.NginxConfigPath)
		add("nginx-config-path", err == nil, o.NginxConfigPath)
	} else {
		add("nginx-config-path", false, "not configured")
	}
	if o.NginxSchoolConfigDir != "" {
		_, err := os.Stat(o.NginxSchoolConfigDir)
		add("nginx-school-config-dir", err == nil, o.NginxSchoolConfigDir)
	} else {
		add("nginx-school-config-dir", false, "not configured")
	}
	if o.CertDirectory != "" {
		_, err := os.Stat(o.CertDirectory)
		add("certificate-directory", err == nil, o.CertDirectory)
	} else {
		add("certificate-directory", false, "not configured")
	}
	if mode == "doctor" {
		for _, r := range report.Results {
			if strings.HasPrefix(r.Name, "env.") || r.Name == "deployment-root" || r.Name == "shared-network" || r.Name == "docker-access" || strings.HasSuffix(r.Name, "-container") || r.Name == "nginx-config-path" || r.Name == "nginx-school-config-dir" || r.Name == "certificate-directory" {
				if !r.OK {
					report.Ready = false
					return report
				}
			}
		}
		report.Ready = true
	} else {
		report.Ready = true
	}
	return report
}
func Print(report Report) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}
func redact(value string) string {
	for _, part := range strings.Fields(value) {
		if strings.Contains(strings.ToLower(part), "password") || strings.Contains(strings.ToLower(part), "secret") || strings.Contains(strings.ToLower(part), "token") {
			value = strings.ReplaceAll(value, part, "[redacted]")
		}
	}
	return value
}
func DefaultOptions() Options {
	return Options{DeploymentRoot: os.Getenv("PROVISIONER_DEPLOYMENT_ROOT"), SharedNetwork: os.Getenv("PROVISIONER_SHARED_NETWORK"), NginxContainer: os.Getenv("PROVISIONER_NGINX_CONTAINER"), NginxConfigPath: os.Getenv("PROVISIONER_NGINX_CONFIG_PATH"), NginxSchoolConfigDir: os.Getenv("PROVISIONER_NGINX_SCHOOL_CONFIG_DIR"), MySQLContainer: os.Getenv("PROVISIONER_MYSQL_CONTAINER"), RedisContainer: os.Getenv("PROVISIONER_REDIS_CONTAINER"), CertDirectory: os.Getenv("PROVISIONER_CERT_DIRECTORY")}
}
func SafePath(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	a, _ := filepath.Abs(root)
	b, _ := filepath.Abs(path)
	rel, err := filepath.Rel(a, b)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
