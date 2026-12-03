package connectivity

import (
	"fmt"
	"sync"
	"time"
)

type Simulator struct {
	mu         sync.Mutex
	operations map[string]SimulationResult
	nonces     map[string]string
	endpoints  map[string]endpointOwner
}

type endpointOwner struct{ School, Domain string }

func NewSimulator() *Simulator {
	return &Simulator{operations: map[string]SimulationResult{}, nonces: map[string]string{}, endpoints: map[string]endpointOwner{}}
}

// Simulate validates and advances only an in-memory model. It never contacts
// Docker, Nginx, MySQL, Redis, a network or a credential store.
func (s *Simulator) Simulate(e OperationEnvelope, p Policy, key []byte, keyID string, failAt string) (SimulationResult, error) {
	if err := VerifyEnvelope(e, p, key, keyID, nowUTC()); err != nil {
		return SimulationResult{}, err
	}
	hash, _ := CanonicalPlanHash(e.Plan)
	operationKey := e.Identity.Slug + ":" + e.Operation + ":" + e.IdempotencyKey
	endpointKey := endpointAddressKey(e.Plan.Gateway.Endpoint)
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.operations[operationKey]; ok {
		if old.PlanHash != hash {
			return SimulationResult{}, fmt.Errorf("conflicting idempotency key")
		}
		old.Replayed = true
		return old, nil
	}
	if oldNonce, ok := s.nonces[e.Nonce]; ok && oldNonce != operationKey {
		return SimulationResult{}, fmt.Errorf("nonce replay")
	}
	if owner, ok := s.endpoints[endpointKey]; ok && (owner.School != e.Identity.Slug || owner.Domain != e.Plan.Gateway.Domain) {
		return SimulationResult{}, fmt.Errorf("endpoint ownership conflict")
	}
	result := SimulationResult{OperationKey: operationKey, PlanHash: hash, State: Planned, RealApplied: false}
	if failAt == "validate" {
		result.State, result.FailureStep = Failed, "validate"
		s.operations[operationKey] = result
		return result, nil
	}
	result.State = Validated
	if failAt == "prepare" {
		result.State, result.FailureStep = RecoveryRequired, "prepare"
		s.operations[operationKey] = result
		s.nonces[e.Nonce] = operationKey
		return result, nil
	}
	result.State = Prepared
	if failAt == "activate" {
		result.State, result.FailureStep = RecoveryRequired, "activate"
		s.operations[operationKey] = result
		s.nonces[e.Nonce] = operationKey
		return result, nil
	}
	result.State = ActivationPending
	s.endpoints[endpointKey] = endpointOwner{School: e.Identity.Slug, Domain: e.Plan.Gateway.Domain}
	result.State = ActiveSimulated
	s.operations[operationKey] = result
	s.nonces[e.Nonce] = operationKey
	return result, nil
}

func (e OperationEnvelope) EndpointKey() string { return e.Plan.Gateway.Endpoint.EndpointID }
func endpointAddressKey(e Endpoint) string {
	return fmt.Sprintf("%s:%s:%d", e.AddressFamily, e.LoopbackAddr, e.Port)
}
func nowUTC() (t time.Time) { return time.Now().UTC() }
