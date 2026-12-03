package connectivity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	OperationValidate = "validate_school_connectivity"
	OperationGateway  = "plan_gateway_registration"
	OperationEgress   = "plan_egress_policy"
	OperationHandoff  = "plan_credential_handoff"
	OperationActivate = "simulate_connectivity_activation"
	OperationRecover  = "simulate_connectivity_recovery"
	ProjectPrefix     = "educraft-school-"
	ProductionNetwork = "educraft-docker_app-network"
)

var allowedOperations = map[string]bool{OperationValidate: true, OperationGateway: true, OperationEgress: true, OperationHandoff: true, OperationActivate: true, OperationRecover: true}
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
var domainPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

type Identity struct {
	SchoolID   string `json:"school_id"`
	SchoolCode string `json:"school_code"`
	Slug       string `json:"slug"`
	Project    string `json:"project"`
}

type Endpoint struct {
	EndpointID    string `json:"endpoint_id"`
	AddressFamily string `json:"address_family"`
	LoopbackAddr  string `json:"loopback_address"`
	Port          int    `json:"port"`
	WebResourceID string `json:"web_resource_id"`
}

type EndpointOwnership struct {
	DeploymentID string    `json:"deployment_id"`
	PlanHash     string    `json:"plan_hash"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type GatewayPolicy struct {
	Domain         string            `json:"domain"`
	RoutingNetwork string            `json:"routing_network"`
	Endpoint       Endpoint          `json:"endpoint"`
	Owner          EndpointOwnership `json:"owner"`
}

type MySQLEgressPolicy struct {
	Destination string `json:"destination"`
	Port        int    `json:"port"`
	Schema      string `json:"schema"`
	Username    string `json:"username"`
	Credential  string `json:"credential_ref"`
	MaxConns    int    `json:"max_connections"`
}

type RedisEgressPolicy struct {
	Destination string `json:"destination"`
	Port        int    `json:"port"`
	ACL         string `json:"acl"`
	KeyPrefix   string `json:"key_prefix"`
	Credential  string `json:"credential_ref"`
	MaxConns    int    `json:"max_connections"`
}

type EgressPolicy struct {
	MySQL MySQLEgressPolicy `json:"mysql"`
	Redis RedisEgressPolicy `json:"redis"`
}

type CredentialReference struct {
	ReferenceID string    `json:"reference_id"`
	Kind        string    `json:"kind"`
	Owner       string    `json:"owner"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type CredentialLifecycle string

const (
	CredentialIssued           CredentialLifecycle = "issued"
	CredentialDeliveryPending  CredentialLifecycle = "delivery_pending"
	CredentialActive           CredentialLifecycle = "active"
	CredentialRotationPending  CredentialLifecycle = "rotation_pending"
	CredentialRevoked          CredentialLifecycle = "revoked"
	CredentialRecoveryRequired CredentialLifecycle = "recovery_required"
)

type ConnectivityPlan struct {
	Version     int                   `json:"version"`
	Identity    Identity              `json:"identity"`
	Gateway     GatewayPolicy         `json:"gateway"`
	Egress      EgressPolicy          `json:"egress"`
	Credentials []CredentialReference `json:"credentials"`
}

type Policy struct {
	ApprovedDomains      map[string]bool `json:"approved_domains"`
	ApprovedDestinations map[string]bool `json:"approved_destinations"` // legacy aggregate; typed maps below are preferred
	ApprovedMySQLTargets map[string]bool `json:"approved_mysql_targets"`
	ApprovedRedisTargets map[string]bool `json:"approved_redis_targets"`
	ApprovedRedisACLs    map[string]bool `json:"approved_redis_acls"`
	ApprovedRoutingName  string          `json:"approved_routing_name"`
	MaxConnections       int             `json:"max_connections"`
}

type OperationEnvelope struct {
	Version        int              `json:"version"`
	Operation      string           `json:"operation"`
	Nonce          string           `json:"nonce"`
	IdempotencyKey string           `json:"idempotency_key"`
	ExpiresAt      time.Time        `json:"expires_at"`
	PlanHash       string           `json:"plan_hash"`
	Identity       Identity         `json:"identity"`
	Plan           ConnectivityPlan `json:"plan"`
	KeyID          string           `json:"key_id"`
	Signature      string           `json:"signature"`
}

type Lifecycle string

const (
	Planned           Lifecycle = "planned"
	Validated         Lifecycle = "validated"
	Prepared          Lifecycle = "prepared"
	ActivationPending Lifecycle = "activation_pending"
	ActiveSimulated   Lifecycle = "active_simulated"
	Failed            Lifecycle = "failed"
	RecoveryRequired  Lifecycle = "recovery_required"
	Revoked           Lifecycle = "revoked"
)

type SimulationResult struct {
	OperationKey string    `json:"operation_key"`
	PlanHash     string    `json:"plan_hash"`
	State        Lifecycle `json:"state"`
	Replayed     bool      `json:"replayed"`
	FailureStep  string    `json:"failure_step,omitempty"`
	RealApplied  bool      `json:"real_applied"`
}

func ValidatePlan(plan ConnectivityPlan, p Policy) error {
	if plan.Version != 1 || !token(plan.Identity.SchoolID) || !token(plan.Identity.SchoolCode) || !slug(plan.Identity.Slug) || plan.Identity.Project != ProjectPrefix+plan.Identity.Slug {
		return fmt.Errorf("invalid school connectivity identity")
	}
	if plan.Gateway.RoutingNetwork != "" || p.ApprovedRoutingName == ProductionNetwork {
		return fmt.Errorf("Docker routing network membership is prohibited")
	}
	if len(p.ApprovedDomains) == 0 || !p.ApprovedDomains[plan.Gateway.Domain] || !domain(plan.Gateway.Domain) {
		return fmt.Errorf("domain is not approved")
	}
	e := plan.Gateway.Endpoint
	if !token(e.EndpointID) || !token(e.WebResourceID) || e.Port < 1024 || e.Port > 65535 || e.AddressFamily != "ipv4" && e.AddressFamily != "ipv6" {
		return fmt.Errorf("endpoint allocation is invalid")
	}
	ip := net.ParseIP(e.LoopbackAddr)
	if (e.AddressFamily == "ipv4" && (ip == nil || ip.To4() == nil || !ip.IsLoopback())) || (e.AddressFamily == "ipv6" && (ip == nil || ip.To4() != nil || !ip.IsLoopback())) {
		return fmt.Errorf("endpoint is not an approved loopback address")
	}
	if !token(plan.Gateway.Owner.DeploymentID) || plan.Gateway.Owner.PlanHash == "" || plan.Gateway.Owner.ExpiresAt.IsZero() || plan.Gateway.Owner.ExpiresAt.Before(time.Now().UTC()) {
		return fmt.Errorf("endpoint ownership is incomplete")
	}
	hash, err := CanonicalPlanHash(plan)
	if err != nil || plan.Gateway.Owner.PlanHash != hash {
		return fmt.Errorf("endpoint ownership plan hash is invalid")
	}
	mysqlTargets := p.ApprovedMySQLTargets
	if len(mysqlTargets) == 0 {
		mysqlTargets = p.ApprovedDestinations
	}
	redisTargets := p.ApprovedRedisTargets
	if len(redisTargets) == 0 {
		redisTargets = p.ApprovedDestinations
	}
	if len("educraft_")+len(plan.Identity.Slug) > 64 || len("school_")+len(plan.Identity.Slug) > 32 || plan.Egress.MySQL.Schema != "educraft_"+strings.ReplaceAll(plan.Identity.Slug, "-", "_") || plan.Egress.MySQL.Username != "school_"+plan.Identity.Slug || plan.Egress.MySQL.Destination == "" || !mysqlTargets[plan.Egress.MySQL.Destination] || plan.Egress.MySQL.Port != 3306 || plan.Egress.MySQL.MaxConns <= 0 || plan.Egress.MySQL.MaxConns > p.MaxConnections || !token(plan.Egress.MySQL.Schema) || !token(plan.Egress.MySQL.Username) || !credentialRef(plan.Egress.MySQL.Credential, plan.Identity.Slug) {
		return fmt.Errorf("MySQL egress policy is invalid")
	}
	if plan.Egress.Redis.Destination == "" || !redisTargets[plan.Egress.Redis.Destination] || plan.Egress.Redis.Port != 6379 || plan.Egress.Redis.MaxConns <= 0 || plan.Egress.Redis.MaxConns > p.MaxConnections || !p.ApprovedRedisACLs[plan.Egress.Redis.ACL] || !strings.HasPrefix(plan.Egress.Redis.KeyPrefix, plan.Identity.Slug+":") || !credentialRef(plan.Egress.Redis.Credential, plan.Identity.Slug) {
		return fmt.Errorf("Redis egress policy is invalid")
	}
	refs := map[string]CredentialReference{}
	for _, c := range plan.Credentials {
		if !credentialRef(c.ReferenceID, plan.Identity.Slug) || c.Owner != plan.Identity.Slug || c.ExpiresAt.IsZero() || c.ExpiresAt.Before(time.Now().UTC()) || (c.Kind != "mysql" && c.Kind != "redis") || refs[c.ReferenceID].ReferenceID != "" {
			return fmt.Errorf("credential reference is invalid")
		}
		refs[c.ReferenceID] = c
	}
	if refs[plan.Egress.MySQL.Credential].Kind != "mysql" || refs[plan.Egress.Redis.Credential].Kind != "redis" {
		return fmt.Errorf("credential reference kind is invalid")
	}
	return nil
}

func CanonicalPlanHash(plan ConnectivityPlan) (string, error) {
	if err := ValidateShape(plan); err != nil {
		return "", err
	}
	canonical := plan
	canonical.Gateway.Owner.PlanHash = ""
	b, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(append([]byte("educraft360-connectivity-plan/v1\n"), b...))
	return hex.EncodeToString(h[:]), nil
}

func DecodePlan(data []byte) (ConnectivityPlan, error) {
	if len(data) > 128<<10 {
		return ConnectivityPlan{}, fmt.Errorf("connectivity plan too large")
	}
	if !utf8.Valid(data) || hasDuplicateJSONKeys(data) != nil {
		return ConnectivityPlan{}, fmt.Errorf("invalid or duplicate JSON fields")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var plan ConnectivityPlan
	if err := dec.Decode(&plan); err != nil {
		return plan, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return ConnectivityPlan{}, fmt.Errorf("trailing JSON")
	}
	return plan, nil
}

func hasDuplicateJSONKeys(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	var scan func() error
	scan = func() error {
		t, err := d.Token()
		if err != nil {
			return err
		}
		if delim, ok := t.(json.Delim); ok {
			switch delim {
			case '{':
				seen := map[string]bool{}
				for d.More() {
					keyToken, tokenErr := d.Token()
					if tokenErr != nil {
						return tokenErr
					}
					key, ok := keyToken.(string)
					if !ok {
						return fmt.Errorf("invalid object key")
					}
					if seen[key] {
						return fmt.Errorf("duplicate key")
					}
					seen[key] = true
					if err := scan(); err != nil {
						return err
					}
				}
				_, err = d.Token()
			case '[':
				for d.More() {
					if err := scan(); err != nil {
						return err
					}
				}
				_, err = d.Token()
			}
		}
		return err
	}
	return scan()
}

func ValidateShape(plan ConnectivityPlan) error {
	if plan.Version != 1 {
		return fmt.Errorf("unsupported connectivity plan version")
	}
	return nil
}

func token(v string) bool { return tokenPattern.MatchString(v) }
func slug(v string) bool {
	if len(v) < 2 || len(v) > 48 || strings.HasPrefix(v, "-") || strings.HasSuffix(v, "-") {
		return false
	}
	for _, r := range v {
		if !(r == '-' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}
func domain(v string) bool              { return strings.ToLower(v) == v && domainPattern.MatchString(v) }
func credentialRef(v, slug string) bool { return token(v) && strings.HasPrefix(v, "credref-"+slug+"-") }

func ValidTransition(from, to Lifecycle) bool {
	switch from {
	case Planned:
		return to == Validated || to == Failed
	case Validated:
		return to == Prepared || to == Failed || to == RecoveryRequired
	case Prepared:
		return to == ActivationPending || to == Failed || to == RecoveryRequired
	case ActivationPending:
		return to == ActiveSimulated || to == Failed || to == RecoveryRequired
	case ActiveSimulated:
		return to == Revoked || to == RecoveryRequired
	case RecoveryRequired:
		return to == Prepared || to == Failed || to == Revoked
	case Failed:
		return to == RecoveryRequired || to == Revoked
	case Revoked:
		return false
	default:
		return false
	}
}
