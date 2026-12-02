package dockerhelper

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

const (
	MutationPrepareNetwork = "prepare_school_network"
	MutationPrepareVolume  = "prepare_school_volume"
	MutationCreateApp      = "create_school_app_container"
	MutationCreateWeb      = "create_school_web_container"
	MutationStart          = "start_school_containers"
	MutationInspect        = "inspect_school_deployment"
)

type MutationLifecycle string

const (
	LifecyclePlanned  MutationLifecycle = "planned"
	LifecyclePrepared MutationLifecycle = "prepared"
	LifecycleCreated  MutationLifecycle = "created"
	LifecycleStarted  MutationLifecycle = "started"
	LifecycleHealthy  MutationLifecycle = "healthy"
	LifecycleFailed   MutationLifecycle = "failed"
	LifecycleRecovery MutationLifecycle = "recovery_required"
)

type MutationRequest struct {
	Version        int                  `json:"version"`
	Operation      string               `json:"operation"`
	SchoolSlug     string               `json:"school_slug"`
	ProjectName    string               `json:"project_name"`
	PlanHash       string               `json:"plan_hash"`
	Nonce          string               `json:"nonce"`
	IdempotencyKey string               `json:"idempotency_key"`
	Plan           DockerDeploymentPlan `json:"plan"`
}

type PlannedResource struct {
	Kind               string            `json:"kind"`
	Name               string            `json:"name"`
	StableDeploymentID string            `json:"stable_deployment_id"`
	SchoolSlug         string            `json:"school_slug"`
	ProjectName        string            `json:"project_name"`
	PlanHash           string            `json:"plan_hash"`
	OperationNonce     string            `json:"operation_nonce"`
	Persistent         bool              `json:"persistent"`
	Labels             map[string]string `json:"labels"`
}

type MutationPlan struct {
	Operation    string            `json:"operation"`
	SchoolSlug   string            `json:"school_slug"`
	ProjectName  string            `json:"project_name"`
	PlanHash     string            `json:"plan_hash"`
	Resources    []PlannedResource `json:"resources"`
	Dependencies []string          `json:"dependencies"`
}

func BuildMutationPlan(req MutationRequest, policy Policy) (MutationPlan, error) {
	if req.Version != 1 || !safeMeta(req.Operation) || !safeMeta(req.SchoolSlug) || !safeMeta(req.Nonce) || !safeMeta(req.IdempotencyKey) {
		return MutationPlan{}, fmt.Errorf("invalid mutation metadata")
	}
	if req.ProjectName != ProjectPrefix+req.SchoolSlug || req.Plan.SchoolSlug != req.SchoolSlug || req.Plan.ProjectName != req.ProjectName {
		return MutationPlan{}, fmt.Errorf("stable school identity mismatch")
	}
	if !mutationAllowed(req.Operation) {
		return MutationPlan{}, fmt.Errorf("mutation operation is not approved")
	}
	result, err := ValidatePlan(req.Plan, policy)
	if err != nil {
		return MutationPlan{}, err
	}
	if req.PlanHash != result.PlanHash {
		return MutationPlan{}, fmt.Errorf("mutation plan hash mismatch")
	}
	labels := func(kind, name string, persistent bool) map[string]string {
		return map[string]string{"educraft360.managed": "true", "educraft360.school_slug": req.SchoolSlug, "educraft360.project": req.ProjectName, "educraft360.plan_hash": result.PlanHash, "educraft360.operation_nonce": req.Nonce, "educraft360.resource_kind": kind, "educraft360.persistent": fmt.Sprintf("%t", persistent), "educraft360.resource_name": name}
	}
	resource := func(kind, name string, persistent bool) PlannedResource {
		return PlannedResource{Kind: kind, Name: name, StableDeploymentID: req.ProjectName, SchoolSlug: req.SchoolSlug, ProjectName: req.ProjectName, PlanHash: result.PlanHash, OperationNonce: req.Nonce, Persistent: persistent, Labels: labels(kind, name, persistent)}
	}
	resources := []PlannedResource{}
	deps := []string{}
	switch req.Operation {
	case MutationPrepareNetwork:
		resources = append(resources, resource("network", req.Plan.Network.PrivateNetwork, false))
	case MutationPrepareVolume:
		for _, v := range req.Plan.Volumes {
			resources = append(resources, resource("volume", v.Name, v.Persistent))
		}
	case MutationCreateApp:
		resources = append(resources, resource("container", req.Plan.App.Name, false))
		deps = append(deps, req.Plan.Network.PrivateNetwork, req.Plan.Volumes[0].Name, req.Plan.Volumes[1].Name)
	case MutationCreateWeb:
		resources = append(resources, resource("container", req.Plan.Web.Name, false))
		deps = append(deps, req.Plan.Network.PrivateNetwork)
	case MutationStart, MutationInspect:
		resources = append(resources, resource("container", req.Plan.App.Name, false), resource("container", req.Plan.Web.Name, false), resource("network", req.Plan.Network.PrivateNetwork, false))
		for _, v := range req.Plan.Volumes {
			resources = append(resources, resource("volume", v.Name, v.Persistent))
		}
	}
	sort.Strings(deps)
	return MutationPlan{Operation: req.Operation, SchoolSlug: req.SchoolSlug, ProjectName: req.ProjectName, PlanHash: result.PlanHash, Resources: resources, Dependencies: deps}, nil
}

func mutationAllowed(op string) bool {
	switch op {
	case MutationPrepareNetwork, MutationPrepareVolume, MutationCreateApp, MutationCreateWeb, MutationStart, MutationInspect:
		return true
	}
	return false
}

type SimResource struct {
	PlannedResource
	State MutationLifecycle
}
type SimOperation struct {
	Key       string
	Nonce     string
	PlanHash  string
	State     MutationLifecycle
	Resources []string
	UpdatedAt time.Time
}
type SimulationResult struct {
	Plan      MutationPlan
	Operation SimOperation
	Reused    bool
}
type Simulator struct {
	mu         sync.Mutex
	resources  map[string]SimResource
	operations map[string]SimOperation
	nonces     map[string]string
	FailAfter  MutationLifecycle
}

func NewSimulator() *Simulator {
	return &Simulator{resources: map[string]SimResource{}, operations: map[string]SimOperation{}, nonces: map[string]string{}}
}

func (s *Simulator) Execute(req MutationRequest, policy Policy) (SimulationResult, error) {
	plan, err := BuildMutationPlan(req, policy)
	if err != nil {
		return SimulationResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := req.SchoolSlug + ":" + req.Operation + ":" + req.IdempotencyKey
	if prior, ok := s.operations[key]; ok {
		if prior.PlanHash != plan.PlanHash {
			return SimulationResult{}, fmt.Errorf("conflicting idempotency key")
		}
		return SimulationResult{Plan: plan, Operation: prior, Reused: true}, nil
	}
	if priorKey, ok := s.nonces[req.Nonce]; ok && priorKey != key {
		return SimulationResult{}, fmt.Errorf("nonce replay")
	}
	op := SimOperation{Key: key, Nonce: req.Nonce, PlanHash: plan.PlanHash, State: LifecyclePlanned, UpdatedAt: time.Now().UTC()}
	s.operations[key] = op
	s.nonces[req.Nonce] = key
	for _, planned := range plan.Resources {
		resourceKey := planned.Kind + ":" + planned.Name
		if existing, ok := s.resources[resourceKey]; ok {
			expected := DockerResourceIdentity{Kind: planned.Kind, Name: planned.Name, StableDeploymentID: planned.StableDeploymentID, SchoolSlug: planned.SchoolSlug, ProjectName: planned.ProjectName, PlanHash: planned.PlanHash, OperationNonce: planned.OperationNonce, Persistent: planned.Persistent}
			observed := DockerResourceIdentity{Kind: existing.Kind, Name: existing.Name, StableDeploymentID: existing.StableDeploymentID, SchoolSlug: existing.SchoolSlug, ProjectName: existing.ProjectName, PlanHash: existing.PlanHash, OperationNonce: existing.OperationNonce, Persistent: existing.Persistent}
			var ownershipErr error
			if planned.Persistent {
				ownershipErr = ValidatePersistentResourceOwnership(expected, observed)
			} else {
				ownershipErr = ValidateResourceOwnership(expected, observed, true)
			}
			if ownershipErr != nil {
				op.State = LifecycleFailed
				s.operations[key] = op
				return SimulationResult{}, fmt.Errorf("resource ownership conflict: %w", ownershipErr)
			}
			target := lifecycleForOperation(req.Operation)
			if req.Operation == MutationStart && planned.Kind != "container" {
				target = existing.State
			}
			if req.Operation == MutationInspect {
				target = existing.State
			}
			if !validLifecycleTransition(existing.State, target) {
				op.State = LifecycleFailed
				s.operations[key] = op
				return SimulationResult{}, fmt.Errorf("invalid lifecycle transition: %s to %s", existing.State, target)
			}
		} else if req.Operation == MutationInspect || req.Operation == MutationStart {
			op.State = LifecycleFailed
			s.operations[key] = op
			return SimulationResult{}, fmt.Errorf("required resource is missing")
		}
		if _, ok := s.resources[resourceKey]; !ok {
			s.resources[resourceKey] = SimResource{PlannedResource: planned, State: LifecyclePrepared}
		}
	}
	op.State = lifecycleForOperation(req.Operation)
	op.Resources = make([]string, 0, len(plan.Resources))
	for _, r := range plan.Resources {
		op.Resources = append(op.Resources, r.Kind+":"+r.Name)
		x := s.resources[r.Kind+":"+r.Name]
		if req.Operation != MutationInspect && !(req.Operation == MutationStart && r.Kind != "container") {
			x.State = op.State
			s.resources[r.Kind+":"+r.Name] = x
		}
	}
	op.UpdatedAt = time.Now().UTC()
	if s.FailAfter != "" && op.State == s.FailAfter {
		op.State = LifecycleRecovery
		for _, resource := range plan.Resources {
			resourceKey := resource.Kind + ":" + resource.Name
			current := s.resources[resourceKey]
			current.State = LifecycleRecovery
			s.resources[resourceKey] = current
		}
		s.operations[key] = op
		return SimulationResult{Plan: plan, Operation: op}, fmt.Errorf("simulated failure after %s", s.FailAfter)
	}
	s.operations[key] = op
	return SimulationResult{Plan: plan, Operation: op}, nil
}

func lifecycleForOperation(op string) MutationLifecycle {
	switch op {
	case MutationPrepareNetwork, MutationPrepareVolume:
		return LifecyclePrepared
	case MutationCreateApp, MutationCreateWeb:
		return LifecycleCreated
	case MutationStart:
		return LifecycleStarted
	case MutationInspect:
		return LifecycleHealthy
	}
	return LifecycleFailed
}

func validLifecycleTransition(from, to MutationLifecycle) bool {
	if from == to {
		return true
	}
	switch from {
	case LifecyclePlanned:
		return to == LifecyclePrepared || to == LifecycleFailed || to == LifecycleRecovery
	case LifecyclePrepared:
		return to == LifecycleCreated || to == LifecycleFailed || to == LifecycleRecovery
	case LifecycleCreated:
		return to == LifecycleStarted || to == LifecycleFailed || to == LifecycleRecovery
	case LifecycleStarted:
		return to == LifecycleHealthy || to == LifecycleFailed || to == LifecycleRecovery
	case LifecycleHealthy, LifecycleFailed, LifecycleRecovery:
		return false
	default:
		return false
	}
}

func (s *Simulator) Rollback(school, project, planHash, nonce string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, resource := range s.resources {
		if resource.SchoolSlug != school || resource.ProjectName != project || resource.PlanHash != planHash || resource.OperationNonce != nonce {
			continue
		}
		if resource.Persistent {
			continue
		}
		delete(s.resources, key)
	}
	return nil
}

func (s *Simulator) Resource(kind, name string) (SimResource, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.resources[kind+":"+name]
	return r, ok
}

func SimulateEnvelope(env DockerOperationEnvelope, policy Policy, sim *Simulator) (SimulationResult, error) {
	if env.AuthorizedOperation != MutationPrepareNetwork && env.AuthorizedOperation != MutationPrepareVolume && env.AuthorizedOperation != MutationCreateApp && env.AuthorizedOperation != MutationCreateWeb && env.AuthorizedOperation != MutationStart && env.AuthorizedOperation != MutationInspect {
		return SimulationResult{}, fmt.Errorf("operation is not approved for simulation")
	}
	if _, err := VerifyEnvelope(env, policy, time.Now().UTC()); err != nil {
		return SimulationResult{}, err
	}
	hash, err := CanonicalPlanHash(env.Plan)
	if err != nil {
		return SimulationResult{}, err
	}
	return sim.Execute(MutationRequest{Version: 1, Operation: env.AuthorizedOperation, SchoolSlug: env.Plan.SchoolSlug, ProjectName: env.Plan.ProjectName, PlanHash: hash, Nonce: env.Nonce, IdempotencyKey: env.IdempotencyKey, Plan: env.Plan}, policy)
}
