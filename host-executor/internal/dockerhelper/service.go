package dockerhelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/auth"
)

type Service struct {
	Config ServiceConfig
	state  *operationStore
	audit  *auditLog
	sem    chan struct{}
	rateMu sync.Mutex
	rate   map[uint32][]time.Time
}

func NewService(c ServiceConfig) (*Service, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if err := secureParent(c.StatePath); err != nil {
		return nil, err
	}
	if err := secureParent(c.AuditPath); err != nil {
		return nil, err
	}
	if err := secureParent(c.SocketPath); err != nil {
		return nil, err
	}
	a, err := openAudit(c.AuditPath)
	if err != nil {
		return nil, err
	}
	s := &Service{Config: c, state: &operationStore{path: c.StatePath}, audit: a, sem: make(chan struct{}, c.MaxConcurrent), rate: map[uint32][]time.Time{}}
	if err = s.state.recover(); err != nil {
		a.Close()
		return nil, err
	}
	return s, nil
}
func (s *Service) Close() error {
	if s.audit != nil {
		return s.audit.Close()
	}
	return nil
}

func (s *Service) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/v1/healthz", s.health)
	m.HandleFunc("/v1/docker/validate", s.validate)
	m.HandleFunc("/v1/docker/mutate", s.mutate)
	m.HandleFunc("/v1/docker/inspect", s.mutate)
	m.HandleFunc("/v1/docker/recover", s.recover)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred, ok := auth.CredentialsFromContext(r.Context())
		if !ok || !auth.AllowedWithPolicy(r.Context(), s.Config.AllowedUIDs, s.Config.AllowedGIDs, s.Config.PeerPolicy) {
			s.failAudit(w, "", "denied", r.URL.Path)
			return
		}
		if !s.admit(cred.UID) {
			writeServiceJSON(w, http.StatusTooManyRequests, map[string]any{"error": "rate or capacity limit"})
			return
		}
		defer func() { <-s.sem }()
		m.ServeHTTP(w, r)
	})
}
func (s *Service) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeServiceJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	writeServiceJSON(w, 200, map[string]any{"status": "ok", "dry_run": true, "docker_daemon": false})
}
func (s *Service) validate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeServiceJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes))
	dec.DisallowUnknownFields()
	var env DockerOperationEnvelope
	if err := dec.Decode(&env); err != nil {
		writeServiceJSON(w, 400, map[string]any{"error": "invalid request"})
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeServiceJSON(w, 400, map[string]any{"error": "trailing JSON"})
		return
	}
	result, err := VerifyEnvelope(env, s.Config.Policy, time.Now().UTC())
	if err != nil {
		s.failAudit(w, env.Nonce, "rejected", "authorization_failed")
		return
	}
	unlock, err := s.state.lockSchool(env.Plan.SchoolSlug)
	if err != nil {
		writeServiceJSON(w, 503, map[string]any{"error": "school busy"})
		return
	}
	defer unlock()
	rec, replay, err := s.state.begin(env, result)
	if err != nil {
		status := 409
		if auditErr := s.audit.write(env.Nonce, "replay_rejected", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, "state_conflict"); auditErr != nil {
			writeServiceJSON(w, 503, map[string]any{"error": "audit unavailable"})
			return
		}
		writeServiceJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if replay {
		if err = s.audit.write(env.Nonce, "idempotent", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, ""); err != nil {
			writeServiceJSON(w, 503, map[string]any{"error": "audit unavailable"})
			return
		}
		writeServiceJSON(w, 200, validationResponse{RequestID: env.Nonce, Valid: true, DryRun: true, State: rec.State, PlanHash: rec.PlanHash, StableID: rec.StableID})
		return
	}
	if err = s.audit.write(env.Nonce, "validated", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, ""); err != nil {
		writeServiceJSON(w, 503, map[string]any{"error": "audit unavailable"})
		return
	}
	writeServiceJSON(w, 200, validationResponse{RequestID: env.Nonce, Valid: true, DryRun: true, State: rec.State, PlanHash: result.PlanHash, StableID: result.StableID})
}

func (s *Service) mutate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeServiceJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	if s.Config.MutationExecutor == nil {
		writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Docker mutations are disabled"})
		return
	}
	var env DockerOperationEnvelope
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		writeServiceJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeServiceJSON(w, http.StatusBadRequest, map[string]any{"error": "trailing JSON"})
		return
	}
	if env.AuthorizedOperation == OperationValidate {
		writeServiceJSON(w, http.StatusBadRequest, map[string]any{"error": "operation is not a mutation"})
		return
	}
	if !operationAllowedOnRoute(r.URL.Path, env.AuthorizedOperation) {
		writeServiceJSON(w, http.StatusBadRequest, map[string]any{"error": "operation is not allowed on this endpoint"})
		return
	}
	result, err := VerifyEnvelope(env, s.Config.Policy, time.Now().UTC())
	if err != nil {
		s.failAudit(w, env.Nonce, "rejected", "authorization_failed")
		return
	}
	unlock, err := s.state.lockSchool(env.Plan.SchoolSlug)
	if err != nil {
		writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "school busy"})
		return
	}
	defer unlock()
	rec, replay, err := s.state.begin(env, result)
	if err != nil {
		if auditErr := s.audit.write(env.Nonce, "mutation_replay_rejected", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, "state_conflict"); auditErr != nil {
			writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "audit unavailable"})
			return
		}
		writeServiceJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	if replay {
		if err := s.audit.write(env.Nonce, "mutation_idempotent", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, ""); err != nil {
			writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "audit unavailable"})
			return
		}
		writeServiceJSON(w, http.StatusOK, MutationExecutionResult{State: rec.State, Ready: rec.State == "ready"})
		return
	}
	if err := s.audit.write(env.Nonce, "mutation_authorized", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, ""); err != nil {
		writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "audit unavailable"})
		return
	}
	execution, err := s.Config.MutationExecutor.Execute(r.Context(), env, result)
	if err != nil {
		_ = s.state.update(rec.Key, "recovery_required")
		if auditErr := s.audit.write(env.Nonce, "mutation_failed", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, "execution_failed"); auditErr != nil {
			writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "audit unavailable"})
			return
		}
		writeServiceJSON(w, http.StatusConflict, map[string]any{"error": "Docker operation failed; recovery required"})
		return
	}
	if execution.State == "" {
		writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Docker operation returned no lifecycle state"})
		return
	}
	if err := s.state.update(rec.Key, execution.State); err != nil {
		writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "operation state persistence failed"})
		return
	}
	if err := s.audit.write(env.Nonce, "mutation_completed", env.AuthorizedOperation, env.Plan.SchoolSlug, env.PlanHash, execution.State); err != nil {
		_ = s.state.update(rec.Key, "recovery_required")
		writeServiceJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "audit unavailable"})
		return
	}
	writeServiceJSON(w, http.StatusOK, execution)
}

func operationAllowedOnRoute(path, operation string) bool {
	switch path {
	case "/v1/docker/inspect":
		return operation == OperationHealth
	case "/v1/docker/recover":
		return operation == MutationRecover
	case "/v1/docker/mutate":
		return operation == MutationPrepareNetwork || operation == MutationPrepareVolume || operation == MutationCreateApp || operation == MutationCreateWeb || operation == MutationStart || operation == MutationStop
	default:
		return false
	}
}

func (s *Service) recover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeServiceJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	// Recovery uses the same signed mutation path; callers must supply a
	// recover operation envelope and the injected executor remains the only code
	// allowed to touch the daemon.
	s.mutate(w, r)
}

type validationResponse struct {
	RequestID string `json:"request_id"`
	Valid     bool   `json:"valid"`
	DryRun    bool   `json:"dry_run"`
	State     string `json:"state"`
	PlanHash  string `json:"plan_hash"`
	StableID  string `json:"stable_deployment_id"`
}

func (s *Service) admit(uid uint32) bool {
	select {
	case s.sem <- struct{}{}:
	default:
		return false
	}
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	now := time.Now()
	xs := s.rate[uid]
	cut := now.Add(-time.Minute)
	j := 0
	for _, t := range xs {
		if t.After(cut) {
			xs[j] = t
			j++
		}
	}
	xs = xs[:j]
	if len(xs) >= s.Config.MaxPerMinute {
		<-s.sem
		return false
	}
	s.rate[uid] = append(xs, now)
	return true
}
func (s *Service) failAudit(w http.ResponseWriter, id, event, detail string) {
	if s.audit.write(id, event, "", "", "", detail) != nil {
		writeServiceJSON(w, 503, map[string]any{"error": "audit unavailable"})
		return
	}
	writeServiceJSON(w, 403, map[string]any{"error": "forbidden"})
}

type auditLog struct {
	mu   sync.Mutex
	file *os.File
}

func (a *auditLog) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.file.Close()
}

func openAudit(path string) (*auditLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return nil, err
	}
	if err := verifyOwnedDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if i, e := os.Lstat(path); e == nil && (i.Mode()&os.ModeSymlink != 0 || !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0) {
		return nil, fmt.Errorf("audit path is unsafe")
	}
	f, e := openAuditFile(path)
	if e != nil {
		return nil, e
	}
	return &auditLog{file: f}, nil
}
func (a *auditLog) write(id, event, op, school, hash, detail string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, e := json.Marshal(map[string]any{"time": time.Now().UTC(), "request_id": boundedAudit(id), "event": boundedAudit(event), "operation": boundedAudit(op), "school": boundedAudit(school), "plan_hash": boundedAudit(hash), "detail": boundedAudit(detail)})
	if e != nil {
		return e
	}
	if e = validateAuditFile(a.file); e != nil {
		return e
	}
	if _, e = a.file.Write(append(b, '\n')); e != nil {
		return e
	}
	return a.file.Sync()
}
func boundedAudit(v string) string {
	if len(v) > 64 {
		v = v[:64]
	}
	for _, r := range v {
		if r < 0x20 || r > 0x7e {
			return "[redacted]"
		}
	}
	return v
}
func writeServiceJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type servicePeerConn struct {
	net.Conn
	cred auth.Credentials
}
type servicePeerListener struct{ *net.UnixListener }

func (l *servicePeerListener) Accept() (net.Conn, error) {
	c, e := l.UnixListener.Accept()
	if e != nil {
		return nil, e
	}
	cred, e := auth.PeerCredentials(c)
	if e != nil {
		c.Close()
		return nil, e
	}
	return &servicePeerConn{Conn: c, cred: cred}, nil
}
func (s *Service) Serve(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.Config.SocketPath), 0750); err != nil {
		return err
	}
	if err := prepareServiceSocket(s.Config.SocketPath); err != nil {
		return err
	}
	raw, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.Config.SocketPath, Net: "unix"})
	if err != nil {
		return err
	}
	if err = os.Chmod(s.Config.SocketPath, 0660); err != nil {
		raw.Close()
		return err
	}
	if info, statErr := os.Lstat(s.Config.SocketPath); statErr != nil || info.Mode().Perm() != 0660 {
		raw.Close()
		return fmt.Errorf("socket permissions could not be verified")
	}
	l := &servicePeerListener{raw}
	h := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		if p, ok := c.(*servicePeerConn); ok {
			return auth.WithCredentials(ctx, p.cred)
		}
		return ctx
	}}
	go func() {
		<-ctx.Done()
		x, c := context.WithTimeout(context.Background(), 5*time.Second)
		_ = h.Shutdown(x)
		c()
		_ = raw.Close()
	}()
	if err = h.Serve(l); err == http.ErrServerClosed {
		return nil
	}
	return err
}
func prepareServiceSocket(path string) error {
	d := filepath.Dir(path)
	i, e := os.Lstat(d)
	if e != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("socket directory is unsafe")
	}
	if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("socket directory ownership is unsafe")
	}
	if i, e = os.Lstat(path); e == nil {
		if i.Mode()&os.ModeSymlink != 0 || i.Mode()&os.ModeSocket == 0 || i.Mode().Perm()&0007 != 0 {
			return fmt.Errorf("socket path is unsafe")
		}
		if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
			return fmt.Errorf("socket ownership is unsafe")
		}
		if c, e := net.DialTimeout("unix", path, 200*time.Millisecond); e == nil {
			c.Close()
			return fmt.Errorf("another helper is listening")
		}
		if !errors.Is(e, syscall.ECONNREFUSED) {
			return fmt.Errorf("socket cannot be proven stale")
		}
		return os.Remove(path)
	} else if !os.IsNotExist(e) {
		return e
	}
	return nil
}
func verifyOwnedDir(path string) error {
	first := true
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		i, err := os.Lstat(p)
		if err != nil || i.Mode()&os.ModeSymlink != 0 || !i.IsDir() {
			return fmt.Errorf("directory path is unsafe")
		}
		if first {
			first = false
			if i.Mode().Perm()&0022 != 0 {
				return fmt.Errorf("directory permissions are unsafe")
			}
			if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
				return fmt.Errorf("directory ownership is unsafe")
			}
		}
		next := filepath.Dir(p)
		if next == p {
			return nil
		}
	}
}
