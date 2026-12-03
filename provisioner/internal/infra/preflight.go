package infra

// This file contains read-only production coexistence checks. It deliberately
// does not start Docker, open a Docker socket, bind ports, modify Nginx, or
// create any filesystem resources.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

type CoexistenceConfig struct {
	RootlessSocket    string
	DataRoot          string
	RuntimeDir        string
	ServiceUID        uint32
	ServiceGID        uint32
	ProductionSockets []string
	ProductionRoots   []string
	ReservedPorts     []int
	MinFreeBytes      uint64
	MinCPUs           int
}

type PreflightCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type CoexistenceReport struct {
	Ready  bool             `json:"ready"`
	Checks []PreflightCheck `json:"checks"`
}

// ProductionPreflightConfig contains only non-secret evidence and paths. It is
// intentionally separate from the deployment job so a preflight can never
// acquire credentials or execute infrastructure operations.
type ProductionPreflightConfig struct {
	Coexistence                   CoexistenceConfig
	CentralURL                    string
	ProvisionerID                 string
	ProvisionerSecretConfigured   bool
	SchoolID                      string
	DeploymentSlug                string
	Domain                        string
	AppImage                      string
	WebImage                      string
	DatabaseDestination           string
	RedisDestination              string
	GatewayConfigPath             string
	CertificateDirectory          string
	BackupRoot                    string
	CredentialReferenceConfigured bool
}

type ProductionPreflightReport struct {
	Ready  bool             `json:"ready"`
	Mode   string           `json:"mode"`
	Checks []PreflightCheck `json:"checks"`
}

// RunProductionPreflight is read-only. It validates configuration and local
// filesystem evidence, then deliberately keeps readiness false until the
// independently observed Linux rootless/gateway/database acceptance evidence
// is supplied. It never connects to Docker, MySQL or Redis.
func RunProductionPreflight(ctx context.Context, c ProductionPreflightConfig) ProductionPreflightReport {
	r := ProductionPreflightReport{Mode: "production-preflight"}
	add := func(name string, passed bool, detail string) {
		r.Checks = append(r.Checks, PreflightCheck{Name: name, Passed: passed, Detail: detail})
	}
	coexistence := RunCoexistencePreflight(ctx, c.Coexistence)
	for _, check := range coexistence.Checks {
		add("coexistence."+check.Name, check.Passed, check.Detail)
	}
	add("trusted_authorization", c.CentralURL != "" && c.ProvisionerID != "" && c.ProvisionerSecretConfigured && c.SchoolID != "", "Central URL, provisioner identity, secret presence and school identity are required (values are never printed)")
	add("deployment_identity", validSlug(c.DeploymentSlug), "deployment slug must be a validated school identity")
	add("domain_ownership", validDomain(c.Domain), "domain must be supplied by an approved school record")
	add("app_image_digest", immutableDigest(c.AppImage), "application image must be an approved immutable sha256 digest")
	add("web_image_digest", immutableDigest(c.WebImage), "web image must be an approved immutable sha256 digest")
	add("database_destination", safeDestination(c.DatabaseDestination), "database destination must be explicitly configured")
	add("redis_destination", safeDestination(c.RedisDestination), "Redis destination must be explicitly configured")
	add("credential_reference", c.CredentialReferenceConfigured, "opaque credential handoff evidence is required; plaintext credentials are prohibited")
	add("gateway_configuration", existingPath(c.GatewayConfigPath), "gateway configuration must exist and be operator-owned")
	add("certificate_configuration", existingPath(c.CertificateDirectory), "certificate directory must exist and be operator-owned")
	add("backup_configuration", existingPath(c.BackupRoot), "backup root must exist before persistent school data is provisioned")
	add("independent_production_evidence", false, "requires separately observed rootless daemon, gateway, egress, domain/TLS and rollback evidence on the Ubuntu host")
	r.Ready = true
	for _, check := range r.Checks {
		if !check.Passed {
			r.Ready = false
			break
		}
	}
	return r
}

func immutableDigest(image string) bool {
	image = strings.TrimSpace(image)
	return strings.Contains(image, "@sha256:") && len(image[strings.LastIndex(image, "@sha256:")+8:]) == 64
}
func validSlug(value string) bool {
	if value == "" || len(value) > 63 {
		return false
	}
	for i, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r == '-' && i > 0 && i < len(value)-1) {
			continue
		}
		return false
	}
	return true
}
func validDomain(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && !strings.ContainsAny(value, "/\\ \t\r\n") && strings.Contains(value, ".")
}
func safeDestination(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && !strings.ContainsAny(value, " \t\r\n;|&$`()")
}
func existingPath(path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink == 0
}

type ReadOnlyCoexistencePreflight struct{ Config CoexistenceConfig }

func (p ReadOnlyCoexistencePreflight) Check(ctx context.Context) error {
	if err := p.Config.Validate(); err != nil {
		return err
	}
	r := RunCoexistencePreflight(ctx, p.Config)
	if !r.Ready {
		return fmt.Errorf("production coexistence preflight failed")
	}
	return nil
}

// RunCoexistencePreflight performs only local, read-only checks. A failed or
// incomplete report must block apply mode; it is not evidence that a daemon is
// isolated from production until the separately authenticated rootless daemon
// verification has passed.
func RunCoexistencePreflight(ctx context.Context, c CoexistenceConfig) CoexistenceReport {
	r := CoexistenceReport{}
	add := func(name string, passed bool, detail string) {
		r.Checks = append(r.Checks, PreflightCheck{Name: name, Passed: passed, Detail: detail})
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		add("context", false, "preflight cancelled")
		return r
	default:
	}

	add("service_identity", c.ServiceUID != 0 && c.ServiceGID != 0 && c.ServiceUID != 1, "root and reserved service identities are rejected")
	add("socket_configured", absolute(c.RootlessSocket), "rootless Docker socket must be absolute")
	add("data_root_configured", absolute(c.DataRoot), "rootless data root must be absolute")
	add("runtime_configured", absolute(c.RuntimeDir), "rootless runtime directory must be absolute")
	add("paths_distinct", absolute(c.DataRoot) && absolute(c.RuntimeDir) && !overlap(c.DataRoot, c.RuntimeDir), "data root and runtime directory must not overlap")
	add("production_socket_isolation", !overlapsAny(c.RootlessSocket, c.ProductionSockets) && !isProductionSocket(c.RootlessSocket), "rootless socket does not overlap a production socket")
	add("production_root_isolation", !overlapsAny(c.DataRoot, c.ProductionRoots) && !overlapsAny(c.RuntimeDir, c.ProductionRoots), "rootless paths do not overlap production roots")

	if os.Getenv("DOCKER_HOST") != "" || os.Getenv("DOCKER_CONTEXT") != "" {
		add("ambient_docker_configuration", false, "DOCKER_HOST and DOCKER_CONTEXT must be unset")
	} else {
		add("ambient_docker_configuration", true, "ambient Docker endpoint configuration is absent")
	}

	socketOK := false
	if absolute(c.RootlessSocket) {
		if info, err := os.Lstat(c.RootlessSocket); err == nil {
			st, statOK := info.Sys().(*syscall.Stat_t)
			socketOK = info.Mode()&os.ModeSocket != 0 && info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm()&0077 == 0 && (!statOK || uint64(st.Uid) == uint64(os.Geteuid()))
			if socketOK {
				add("rootless_socket", true, "configured Unix socket is owned and private")
			} else {
				add("rootless_socket", false, "socket type, ownership or permissions are unsafe")
			}
		} else {
			add("rootless_socket", false, "configured rootless socket is unavailable")
		}
	} else {
		add("rootless_socket", false, "configured rootless socket is unavailable")
	}

	add("rootless_paths", verifyOwnedPrivateDir(c.DataRoot, c.ServiceUID) && verifyOwnedPrivateDir(c.RuntimeDir, c.ServiceUID), "rootless data and runtime directories must be private and service-owned")
	add("filesystem_capacity", checkCapacity(c.DataRoot, c.MinFreeBytes), "data root must have the configured free-space reserve")
	add("cpu_capacity", c.MinCPUs > 0 && runtime.NumCPU() >= c.MinCPUs, "host CPU capacity meets the configured minimum")
	add("port_registry", portsAvailable(c.ReservedPorts), "reserved ports are not present in the local kernel socket tables")
	add("independent_verification_required", false, "daemon identity, rootless namespaces and protected-resource egress require the Level 2 Linux evidence harness")

	r.Ready = true
	for _, check := range r.Checks {
		if !check.Passed {
			r.Ready = false
			break
		}
	}
	return r
}

func absolute(path string) bool { return path != "" && filepath.IsAbs(path) }

func isProductionSocket(path string) bool {
	p := filepath.Clean(path)
	return p == "/run/docker.sock" || p == "/var/run/docker.sock"
}

func overlap(a, b string) bool {
	if !absolute(a) || !absolute(b) {
		return true
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	ra, err := filepath.Rel(a, b)
	if err != nil {
		return true
	}
	rb, err := filepath.Rel(b, a)
	if err != nil {
		return true
	}
	return ra == "." || rb == "." || (!strings.HasPrefix(ra, ".."+string(os.PathSeparator)) && ra != "..") || (!strings.HasPrefix(rb, ".."+string(os.PathSeparator)) && rb != "..")
}

func overlapsAny(path string, others []string) bool {
	for _, other := range others {
		if overlap(path, other) {
			return true
		}
	}
	return false
}

func verifyOwnedPrivateDir(path string, uid uint32) bool {
	if !absolute(path) {
		return false
	}
	i, err := os.Lstat(path)
	if err != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0077 != 0 {
		return false
	}
	if st, ok := i.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Uid) == uint64(uid) && uid != 0
	}
	return false
}

func checkCapacity(path string, min uint64) bool {
	if min == 0 {
		return false
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return false
	}
	return uint64(st.Bavail)*uint64(st.Bsize) >= min
}

func portsAvailable(ports []int) bool {
	if len(ports) == 0 {
		return false
	}
	used := map[int]bool{}
	for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(file)
		if err != nil {
			return false
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || !strings.Contains(fields[1], ":") {
				continue
			}
			parts := strings.Split(fields[1], ":")
			if len(parts) != 2 {
				continue
			}
			port, err := strconv.ParseInt(parts[1], 16, 32)
			if err == nil {
				used[int(port)] = true
			}
		}
	}
	for _, port := range ports {
		if port < 1 || port > 65535 || used[port] {
			return false
		}
	}
	return true
}

func (c CoexistenceConfig) Validate() error {
	if !absolute(c.RootlessSocket) || !absolute(c.DataRoot) || !absolute(c.RuntimeDir) {
		return fmt.Errorf("absolute rootless paths are required")
	}
	if c.ServiceUID == 0 || c.ServiceGID == 0 || c.MinFreeBytes == 0 || c.MinCPUs <= 0 {
		return fmt.Errorf("non-root identity and capacity limits are required")
	}
	if overlap(c.DataRoot, c.RuntimeDir) || isProductionSocket(c.RootlessSocket) || overlapsAny(c.RootlessSocket, c.ProductionSockets) || overlapsAny(c.DataRoot, c.ProductionRoots) || overlapsAny(c.RuntimeDir, c.ProductionRoots) {
		return fmt.Errorf("rootless coexistence paths are unsafe")
	}
	return nil
}
