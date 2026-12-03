package connectivity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// DurableSimulator is deliberately a disposable simulation store. It is not
// the production Host Executor operation store and never authorizes real work.
// Production integration must compose this model with the existing executor
// durable operation/audit boundary rather than expose this type as an API.
type DurableSimulator struct {
	Path       string
	AuditPath  string
	LockPath   string
	SchoolLock string
}

type durableState struct {
	Version    int                         `json:"version"`
	Operations map[string]SimulationResult `json:"operations"`
	Nonces     map[string]string           `json:"nonces"`
	Endpoints  map[string]endpointRecord   `json:"endpoints"`
	Domains    map[string]endpointRecord   `json:"domains"`
	Egress     map[string]egressRecord     `json:"egress"`
}

type endpointRecord struct {
	School       string    `json:"school"`
	Domain       string    `json:"domain"`
	PlanHash     string    `json:"plan_hash"`
	OperationKey string    `json:"operation_key"`
	State        Lifecycle `json:"state"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type egressRecord struct {
	School           string    `json:"school"`
	MySQLDestination string    `json:"mysql_destination"`
	RedisDestination string    `json:"redis_destination"`
	MySQLCredential  string    `json:"mysql_credential_ref"`
	RedisCredential  string    `json:"redis_credential_ref"`
	OperationKey     string    `json:"operation_key"`
	PlanHash         string    `json:"plan_hash"`
	State            Lifecycle `json:"state"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type simulationAudit struct {
	At           time.Time `json:"at"`
	OperationKey string    `json:"operation_key"`
	School       string    `json:"school"`
	PlanHash     string    `json:"plan_hash"`
	State        Lifecycle `json:"state"`
	Event        string    `json:"event"`
}

const maxSimulationAuditBytes = 16 << 20
const maxSimulationStateBytes = 16 << 20

func NewDurableSimulator(path, auditPath string) (*DurableSimulator, error) {
	if !filepath.IsAbs(path) || !filepath.IsAbs(auditPath) {
		return nil, fmt.Errorf("absolute distinct simulation paths are required")
	}
	path = filepath.Clean(path)
	auditPath = filepath.Clean(auditPath)
	parent := filepath.Dir(path)
	auditParent := filepath.Dir(auditPath)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return nil, fmt.Errorf("simulation state parent must be a canonical directory")
	}
	resolvedAuditParent, err := filepath.EvalSymlinks(auditParent)
	if err != nil || resolved != resolvedAuditParent {
		return nil, fmt.Errorf("simulation state and audit parents must match")
	}
	path = filepath.Join(resolved, filepath.Base(path))
	auditPath = filepath.Join(resolved, filepath.Base(auditPath))
	if path == auditPath {
		return nil, fmt.Errorf("absolute distinct simulation paths are required")
	}
	d := &DurableSimulator{Path: path, AuditPath: auditPath, LockPath: path + ".lock", SchoolLock: filepath.Join(resolved, ".school-locks")}
	if err := d.prepare(); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *DurableSimulator) prepare() error {
	dir, err := os.Lstat(filepath.Dir(d.Path))
	if err != nil || !dir.IsDir() || dir.Mode()&os.ModeSymlink != 0 || dir.Mode().Perm()&0022 != 0 || !ownedByCurrentUser(dir) {
		return fmt.Errorf("simulation state directory is unsafe")
	}
	if x, err := os.Lstat(d.Path); err == nil {
		if !safeStateFile(x) {
			return fmt.Errorf("simulation state file is unsafe")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if x, err := os.Lstat(d.AuditPath); err == nil {
		if !safeStateFile(x) {
			return fmt.Errorf("simulation audit file is unsafe")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if x, err := os.Lstat(d.LockPath); err == nil {
		if !safeStateFile(x) {
			return fmt.Errorf("simulation lock file is unsafe")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(d.SchoolLock, 0700); err != nil {
		return err
	}
	if i, err := os.Lstat(d.SchoolLock); err != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0077 != 0 || !ownedByCurrentUser(i) {
		return fmt.Errorf("school lock directory is unsafe")
	}
	return nil
}

func ownedByCurrentUser(i os.FileInfo) bool {
	st, ok := i.Sys().(*syscall.Stat_t)
	return !ok || uint64(st.Uid) == uint64(os.Geteuid())
}

func safeStateFile(i os.FileInfo) bool {
	if i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0 {
		return false
	}
	if st, ok := i.Sys().(*syscall.Stat_t); ok && (st.Uid != uint32(os.Geteuid()) || st.Nlink != 1) {
		return false
	}
	return true
}

func (d *DurableSimulator) Simulate(ctx context.Context, e OperationEnvelope, p Policy, key []byte, keyID, failAt string) (SimulationResult, error) {
	if err := VerifyEnvelope(e, p, key, keyID, time.Now().UTC()); err != nil {
		return SimulationResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return SimulationResult{}, err
	}
	if err := d.prepare(); err != nil {
		return SimulationResult{}, err
	}
	global, err := d.lock(d.LockPath)
	if err != nil {
		return SimulationResult{}, err
	}
	defer global()
	school, err := d.lock(filepath.Join(d.SchoolLock, e.Identity.Slug+".lock"))
	if err != nil {
		return SimulationResult{}, err
	}
	defer school()
	state, err := d.load()
	if err != nil {
		return SimulationResult{}, err
	}
	hash, _ := CanonicalPlanHash(e.Plan)
	opKey := e.Identity.Slug + ":" + e.Operation + ":" + e.IdempotencyKey
	if old, ok := state.Operations[opKey]; ok {
		if old.PlanHash != hash {
			return SimulationResult{}, fmt.Errorf("conflicting idempotency key")
		}
		if !d.auditContains(opKey, hash) {
			recovery := d.markRecovery(state, old, e.Identity.Slug, opKey)
			state.Operations[opKey] = recovery
			if saveErr := d.save(state); saveErr != nil {
				return SimulationResult{}, fmt.Errorf("operation requires recovery: audit missing and recovery persistence failed: %w", saveErr)
			}
			return SimulationResult{}, fmt.Errorf("operation requires recovery: audit record missing")
		}
		old.Replayed = true
		return old, nil
	}
	if old, ok := state.Nonces[e.Nonce]; ok && old != opKey {
		return SimulationResult{}, fmt.Errorf("nonce replay")
	}
	endpointKey := endpointAddressKey(e.Plan.Gateway.Endpoint)
	if owner, ok := state.Endpoints[endpointKey]; ok && (owner.School != e.Identity.Slug || owner.Domain != e.Plan.Gateway.Domain) {
		return SimulationResult{}, fmt.Errorf("endpoint ownership conflict")
	}
	if owner, ok := state.Domains[e.Plan.Gateway.Domain]; ok && owner.School != e.Identity.Slug {
		return SimulationResult{}, fmt.Errorf("domain ownership conflict")
	}
	if existing, ok := state.Egress[e.Identity.Slug]; ok && existing.PlanHash != "" && existing.PlanHash != hash {
		return SimulationResult{}, fmt.Errorf("egress ownership conflict")
	}
	if failAt == "before_persist" {
		return SimulationResult{}, fmt.Errorf("simulated persistence failure")
	}
	result := SimulationResult{OperationKey: opKey, PlanHash: hash, State: Planned, RealApplied: false}
	if failAt == "validate" {
		result.State, result.FailureStep = Failed, "validate"
	} else {
		result.State = Validated
	}
	if failAt == "prepare" || failAt == "activate" {
		result.State, result.FailureStep = RecoveryRequired, failAt
	}
	if result.State == Validated {
		result.State = Prepared
	}
	if result.State == Prepared {
		result.State = ActivationPending
	}
	if result.State == ActivationPending && failAt == "" {
		result.State = ActiveSimulated
		state.Endpoints[endpointKey] = endpointRecord{School: e.Identity.Slug, Domain: e.Plan.Gateway.Domain, PlanHash: hash, OperationKey: opKey, State: result.State, UpdatedAt: time.Now().UTC()}
		state.Domains[e.Plan.Gateway.Domain] = state.Endpoints[endpointKey]
	}
	if failAt == "activate" {
		state.Endpoints[endpointKey] = endpointRecord{School: e.Identity.Slug, Domain: e.Plan.Gateway.Domain, PlanHash: hash, OperationKey: opKey, State: RecoveryRequired, UpdatedAt: time.Now().UTC()}
	}
	if result.State == ActiveSimulated {
		state.Egress[e.Identity.Slug] = egressRecord{School: e.Identity.Slug, MySQLDestination: e.Plan.Egress.MySQL.Destination, RedisDestination: e.Plan.Egress.Redis.Destination, MySQLCredential: e.Plan.Egress.MySQL.Credential, RedisCredential: e.Plan.Egress.Redis.Credential, OperationKey: opKey, PlanHash: hash, State: result.State, UpdatedAt: time.Now().UTC()}
	}
	state.Operations[opKey] = result
	state.Nonces[e.Nonce] = opKey
	if failAt == "audit" {
		result = d.markRecovery(state, result, e.Identity.Slug, opKey)
		state.Operations[opKey] = result
		if err := d.save(state); err != nil {
			return SimulationResult{}, err
		}
		return SimulationResult{}, fmt.Errorf("simulated audit failure")
	}
	if err := d.save(state); err != nil {
		return SimulationResult{}, err
	}
	if err := d.audit(simulationAudit{At: time.Now().UTC(), OperationKey: opKey, School: e.Identity.Slug, PlanHash: hash, State: result.State, Event: "simulation_transition"}); err != nil {
		recovery := d.markRecovery(state, result, e.Identity.Slug, opKey)
		state.Operations[opKey] = recovery
		_ = d.save(state)
		return SimulationResult{}, err
	}
	return result, nil
}

func (d *DurableSimulator) markRecovery(state durableState, result SimulationResult, school, operationKey string) SimulationResult {
	for key, owner := range state.Endpoints {
		if owner.OperationKey == operationKey && owner.School == school {
			delete(state.Endpoints, key)
			if current, ok := state.Domains[owner.Domain]; ok && current.OperationKey == operationKey {
				delete(state.Domains, owner.Domain)
			}
		}
	}
	if e, ok := state.Egress[school]; ok && e.OperationKey == operationKey {
		delete(state.Egress, school)
	}
	result.State = RecoveryRequired
	if result.FailureStep == "" {
		result.FailureStep = "audit"
	}
	return result
}

// Recover marks an interrupted simulation as revoked and removes only the
// ephemeral records owned by that operation. Persistent school data is never
// represented by this simulator and is never deleted here.
func (d *DurableSimulator) Recover(ctx context.Context, school, operationKey string) (SimulationResult, error) {
	if err := ctx.Err(); err != nil {
		return SimulationResult{}, err
	}
	if !token(school) || operationKey == "" || !strings.HasPrefix(operationKey, school+":") {
		return SimulationResult{}, fmt.Errorf("invalid recovery identity")
	}
	if err := d.prepare(); err != nil {
		return SimulationResult{}, err
	}
	global, err := d.lock(d.LockPath)
	if err != nil {
		return SimulationResult{}, err
	}
	defer global()
	schoolUnlock, err := d.lock(filepath.Join(d.SchoolLock, school+".lock"))
	if err != nil {
		return SimulationResult{}, err
	}
	defer schoolUnlock()
	state, err := d.load()
	if err != nil {
		return SimulationResult{}, err
	}
	result, ok := state.Operations[operationKey]
	if !ok || result.State != RecoveryRequired {
		return SimulationResult{}, fmt.Errorf("operation is not recoverable")
	}
	for key, owner := range state.Endpoints {
		if owner.OperationKey == operationKey && owner.School == school {
			delete(state.Endpoints, key)
			if current, ok := state.Domains[owner.Domain]; ok && current.OperationKey == operationKey {
				delete(state.Domains, owner.Domain)
			}
		}
	}
	if e, ok := state.Egress[school]; ok && e.OperationKey == operationKey {
		delete(state.Egress, school)
	}
	result.State = Revoked
	state.Operations[operationKey] = result
	if err := d.save(state); err != nil {
		return SimulationResult{}, err
	}
	if err := d.audit(simulationAudit{At: time.Now().UTC(), OperationKey: operationKey, School: school, PlanHash: result.PlanHash, State: Revoked, Event: "simulation_recovery"}); err != nil {
		return SimulationResult{}, err
	}
	return result, nil
}

// Revoke is the simulation-only gateway/egress revocation transition. It
// accepts only an owned active operation and removes ephemeral routing/egress
// records; it never touches persistent school data.
func (d *DurableSimulator) Revoke(ctx context.Context, school, operationKey string) (SimulationResult, error) {
	if err := ctx.Err(); err != nil {
		return SimulationResult{}, err
	}
	if !token(school) || operationKey == "" || !strings.HasPrefix(operationKey, school+":") {
		return SimulationResult{}, fmt.Errorf("invalid revocation identity")
	}
	if err := d.prepare(); err != nil {
		return SimulationResult{}, err
	}
	global, err := d.lock(d.LockPath)
	if err != nil {
		return SimulationResult{}, err
	}
	defer global()
	schoolUnlock, err := d.lock(filepath.Join(d.SchoolLock, school+".lock"))
	if err != nil {
		return SimulationResult{}, err
	}
	defer schoolUnlock()
	state, err := d.load()
	if err != nil {
		return SimulationResult{}, err
	}
	result, ok := state.Operations[operationKey]
	if !ok || result.State != ActiveSimulated {
		return SimulationResult{}, fmt.Errorf("operation is not active")
	}
	result = d.markRecovery(state, result, school, operationKey)
	result.State = Revoked
	result.FailureStep = ""
	state.Operations[operationKey] = result
	if err := d.save(state); err != nil {
		return SimulationResult{}, err
	}
	if err := d.audit(simulationAudit{At: time.Now().UTC(), OperationKey: operationKey, School: school, PlanHash: result.PlanHash, State: Revoked, Event: "simulation_revocation"}); err != nil {
		return SimulationResult{}, err
	}
	return result, nil
}

func (d *DurableSimulator) load() (durableState, error) {
	s := durableState{Version: 1, Operations: map[string]SimulationResult{}, Nonces: map[string]string{}, Endpoints: map[string]endpointRecord{}, Domains: map[string]endpointRecord{}, Egress: map[string]egressRecord{}}
	if i, err := os.Stat(d.Path); err == nil && i.Size() > maxSimulationStateBytes {
		return s, fmt.Errorf("simulation state is too large")
	}
	b, err := readSecureFile(d.Path, maxSimulationStateBytes)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil || s.Version != 1 || s.Operations == nil || s.Nonces == nil || s.Endpoints == nil || s.Domains == nil || s.Egress == nil {
		return s, fmt.Errorf("simulation state is corrupt")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return s, fmt.Errorf("simulation state has trailing data")
	}
	for key, op := range s.Operations {
		if key == "" || op.OperationKey != key || op.RealApplied {
			return s, fmt.Errorf("simulation operation state is invalid")
		}
		if op.PlanHash == "" || len(op.PlanHash) != 64 || !validOperationKey(op.OperationKey) || !validLifecycle(op.State) {
			return s, fmt.Errorf("simulation operation identity is invalid")
		}
	}
	for nonce, operationKey := range s.Nonces {
		if !token(nonce) || !validOperationKey(operationKey) {
			return s, fmt.Errorf("simulation nonce state is invalid")
		}
	}
	for key, owner := range s.Endpoints {
		if key == "" || !slug(owner.School) || !domain(owner.Domain) || !validOperationKey(owner.OperationKey) || owner.PlanHash == "" || owner.State != ActiveSimulated && owner.State != RecoveryRequired {
			return s, fmt.Errorf("simulation endpoint ownership is invalid")
		}
	}
	for key, owner := range s.Domains {
		if !domain(key) || !slug(owner.School) || owner.Domain != key || !validOperationKey(owner.OperationKey) || owner.PlanHash == "" {
			return s, fmt.Errorf("simulation domain ownership is invalid")
		}
	}
	for school, owner := range s.Egress {
		if school != owner.School || !slug(school) || !validOperationKey(owner.OperationKey) || owner.PlanHash == "" || owner.State != ActiveSimulated {
			return s, fmt.Errorf("simulation egress ownership is invalid")
		}
	}
	return s, nil
}

func validOperationKey(v string) bool {
	return len(v) > 0 && len(v) <= 256 && !strings.ContainsAny(v, "\x00\r\n")
}

func validLifecycle(v Lifecycle) bool {
	switch v {
	case Planned, Validated, Prepared, ActivationPending, ActiveSimulated, Failed, RecoveryRequired, Revoked:
		return true
	default:
		return false
	}
}

func (d *DurableSimulator) save(s durableState) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > maxSimulationStateBytes {
		return fmt.Errorf("simulation state limit exceeded")
	}
	tmp, err := os.OpenFile(d.Path+".tmp", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(b); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, d.Path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(d.Path))
}

func (d *DurableSimulator) audit(a simulationAudit) error {
	fd, err := unix.Open(d.AuditPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), d.AuditPath)
	if f == nil {
		_ = unix.Close(fd)
		return fmt.Errorf("simulation audit file unavailable")
	}
	defer f.Close()
	if i, e := f.Stat(); e != nil || !safeStateFile(i) {
		return fmt.Errorf("simulation audit file is unsafe")
	}
	b, _ := json.Marshal(a)
	b = append(b, '\n')
	if i, e := f.Stat(); e != nil || i.Size() > maxSimulationAuditBytes || i.Size()+int64(len(b)) > maxSimulationAuditBytes {
		return fmt.Errorf("simulation audit limit exceeded")
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	return f.Sync()
}

func (d *DurableSimulator) auditContains(operationKey, planHash string) bool {
	b, err := readSecureFile(d.AuditPath, maxSimulationAuditBytes)
	if err != nil {
		return false
	}
	for _, line := range bytesSplitLines(b) {
		var a simulationAudit
		if json.Unmarshal(line, &a) == nil && a.OperationKey == operationKey && a.PlanHash == planHash {
			return true
		}
	}
	return false
}

// readSecureFile opens the final path component without following symlinks and
// validates the opened descriptor, rather than trusting a path checked earlier.
// The parent directory is still an operator-owned path selected at startup;
// replacing ancestors concurrently requires the future Linux descriptor-
// relative production store.
func readSecureFile(path string, max int64) ([]byte, error) {
	fd, err := unix.Open(path, os.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("secure file unavailable")
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil || !safeStateFile(i) || i.Size() > max {
		return nil, fmt.Errorf("secure file is unsafe")
	}
	return io.ReadAll(io.LimitReader(f, max+1))
}

func bytesSplitLines(b []byte) [][]byte { return bytes.Split(bytes.TrimSpace(b), []byte{'\n'}) }

func (d *DurableSimulator) lock(path string) (func(), error) {
	fd, err := unix.Open(path, os.O_CREATE|os.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("lock unavailable")
	}
	if i, e := f.Stat(); e != nil || !safeStateFile(i) {
		_ = f.Close()
		return nil, fmt.Errorf("lock file is unsafe")
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
