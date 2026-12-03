package dockerhelper

import "time"

const (
	ProjectPrefix     = "educraft-school-"
	ProductionNetwork = "educraft-docker_app-network"
	OperationValidate = "validate_school_deployment"
	OperationPrepare  = "prepare_school_deployment"
	OperationStart    = "start_school_deployment"
	OperationHealth   = "inspect_school_deployment"
	OperationRollback = "rollback_school_deployment"
	MutationStop      = "stop_school_containers"
	MutationRecover   = "recover_school_deployment"
)

type DockerDeploymentPlan struct {
	Version       int                   `json:"version"`
	SchoolSlug    string                `json:"school_slug"`
	ProjectName   string                `json:"project_name"`
	ProjectPrefix string                `json:"project_prefix"`
	AppImage      string                `json:"app_image"`
	WebImage      string                `json:"web_image"`
	Network       DockerNetworkPolicy   `json:"network"`
	App           DockerContainerPolicy `json:"app"`
	Web           DockerContainerPolicy `json:"web"`
	Volumes       []DockerVolumePolicy  `json:"volumes"`
	Resources     DockerResourcePolicy  `json:"resources"`
	DeploymentDir string                `json:"deployment_dir"`
	ComposePath   string                `json:"compose_path"`
}

type DockerResourcePolicy struct {
	MemoryMB            int   `json:"memory_mb"`
	CPUs                int   `json:"cpus"`
	PidsLimit           int   `json:"pids_limit"`
	MaxLogBytes         int64 `json:"max_log_bytes"`
	OperationTimeoutSec int   `json:"operation_timeout_seconds"`
	ReadOnlyRootFS      bool  `json:"read_only_rootfs"`
	NoNewPrivileges     bool  `json:"no_new_privileges"`
}

type DockerNetworkPolicy struct {
	PrivateNetwork string `json:"private_network"`
	// PrivateInternal requires the school network to have no external ingress.
	// It is explicit in the plan so a future executor cannot silently weaken it.
	PrivateInternal bool   `json:"private_internal"`
	RoutingNetwork  string `json:"routing_network"`
	WebAlias        string `json:"web_alias"`
}

type DockerContainerPolicy struct {
	Name               string            `json:"name"`
	Service            string            `json:"service"`
	Image              string            `json:"image"`
	Networks           []string          `json:"networks"`
	Aliases            []string          `json:"aliases"`
	HealthCheck        DockerHealthCheck `json:"health_check"`
	Mounts             []DockerMount     `json:"mounts"`
	Privileged         bool              `json:"privileged"`
	HostNetwork        bool              `json:"host_network"`
	HostPID            bool              `json:"host_pid"`
	HostIPC            bool              `json:"host_ipc"`
	Capabilities       []string          `json:"capabilities"`
	PublishedPorts     []int             `json:"published_ports"`
	Command            []string          `json:"command"`
	HostMounts         []string          `json:"host_mounts"`
	DockerSocketMounts []string          `json:"docker_socket_mounts"`
}

type DockerHealthCheck struct {
	Command         string `json:"command"`
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	Retries         int    `json:"retries"`
}

type DockerMount struct {
	VolumeName string `json:"volume_name"`
	Target     string `json:"target"`
	ReadOnly   bool   `json:"read_only"`
}

type DockerVolumePolicy struct {
	Name       string            `json:"name"`
	Persistent bool              `json:"persistent"`
	Labels     map[string]string `json:"labels"`
}

type DockerResourceIdentity struct {
	Kind               string `json:"kind"`
	Name               string `json:"name"`
	StableDeploymentID string `json:"stable_deployment_id"`
	SchoolSlug         string `json:"school_slug"`
	ProjectName        string `json:"project_name"`
	PlanHash           string `json:"plan_hash"`
	OperationNonce     string `json:"operation_nonce"`
	Persistent         bool   `json:"persistent"`
}

type DockerOperationEnvelope struct {
	Version             int                  `json:"version"`
	Nonce               string               `json:"nonce"`
	IdempotencyKey      string               `json:"idempotency_key"`
	ExpiresAt           time.Time            `json:"expires_at"`
	AuthorizedOperation string               `json:"authorized_operation"`
	PlanHash            string               `json:"plan_hash"`
	Plan                DockerDeploymentPlan `json:"plan"`
	KeyID               string               `json:"key_id"`
	Signature           string               `json:"signature"`
}

type DockerValidationResult struct {
	Valid          bool   `json:"valid"`
	PlanHash       string `json:"plan_hash"`
	StableID       string `json:"stable_deployment_id"`
	PrivateNetwork string `json:"private_network"`
	RoutingNetwork string `json:"routing_network"`
	Persistent     bool   `json:"persistent_resources_protected"`
}

type Policy struct {
	ApprovedAppImages      map[string]bool
	ApprovedWebImages      map[string]bool
	ApprovedRoutingNetwork string
	DeploymentRoot         string
	ProjectPrefix          string
	MaxMemoryMB            int
	MaxCPUs                int
	MaxPids                int
	MaxLogBytes            int64
	MaxOperationTimeoutSec int
	SigningKey             string
	SigningKeyID           string
}
