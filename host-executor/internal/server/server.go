package server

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
	"github.com/techknights/educraft360-central/host-executor/internal/config"
	"github.com/techknights/educraft360-central/host-executor/internal/executor"
)

type Server struct {
	Config      config.Config
	Executor    *executor.Executor
	audit       *auditLogger
	docker      *dockerForwarder
	database    *databaseForwarder
	certificate *certificateForwarder
}

func New(c config.Config) (*Server, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	a, err := newAudit(c.AuditLogPath)
	if err != nil {
		return nil, err
	}
	ex := &executor.Executor{Config: c}
	if err := ex.Recover(); err != nil {
		_ = a.file.Close()
		return nil, fmt.Errorf("recover operation state: %w", err)
	}
	s := &Server{Config: c, Executor: ex, audit: a}
	if c.DockerHelperSocket != "" || c.DockerSigningKey != "" || c.DockerSigningKeyID != "" {
		f, ferr := newDockerForwarder(c)
		if ferr != nil {
			_ = a.file.Close()
			return nil, ferr
		}
		s.docker = f
	}
	if c.DBHelperSocket != "" || c.DBSigningKey != "" || c.DBSigningKeyID != "" {
		f, ferr := newDatabaseForwarder(c)
		if ferr != nil {
			_ = a.file.Close()
			return nil, ferr
		}
		s.database = f
	}
	if c.CertificateHelperSocket != "" || c.CertificateSigningKey != "" || c.CertificateSigningKeyID != "" {
		f, ferr := newCertificateForwarder(c)
		if ferr != nil {
			_ = a.file.Close()
			return nil, ferr
		}
		s.certificate = f
	}
	return s, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/healthz", s.health)
	mux.HandleFunc("/v1/deployments/validate", s.validate)
	mux.HandleFunc("/v1/operations/validate", s.validateEnvelope)
	mux.HandleFunc("/v1/docker/execute", s.dockerExecute)
	mux.HandleFunc("/v1/database/execute", s.databaseExecute)
	mux.HandleFunc("/v1/certificates/validate", s.certificateValidate)
	mux.HandleFunc("/v1/certificates/issue", s.certificateIssue)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if !boundedIdentifier(requestID) {
			requestID = fmt.Sprintf("req-%d", time.Now().UnixNano())
		}
		if !auth.AllowedWithPolicy(r.Context(), s.Config.AllowedUIDs, s.Config.AllowedGIDs, s.Config.EffectivePeerPolicy()) {
			if err := s.audit.write(requestID, "denied", r.URL.Path, "peer credentials rejected"); err != nil {
				writeError(w, http.StatusServiceUnavailable, requestID, "audit logging unavailable")
				return
			}
			writeError(w, http.StatusForbidden, requestID, "forbidden")
			return
		}
		if err := s.audit.write(requestID, "accepted", r.URL.Path, ""); err != nil {
			writeError(w, http.StatusServiceUnavailable, requestID, "audit logging unavailable")
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *Server) validateEnvelope(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeError(w, http.StatusMethodNotAllowed, "", "method not allowed")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	var env executor.OperationEnvelope
	if err := dec.Decode(&env); err != nil {
		writeError(w, http.StatusBadRequest, "", "invalid operation envelope")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "", "trailing JSON")
		return
	}
	plan, err := s.Executor.ValidateEnvelope(env)
	if err != nil {
		if auditErr := s.audit.write(env.Request.RequestID, "rejected", r.URL.Path, err.Error()); auditErr != nil {
			writeError(w, http.StatusServiceUnavailable, env.Request.RequestID, "audit logging unavailable")
			return
		}
		writeError(w, http.StatusBadRequest, env.Request.RequestID, err.Error())
		return
	}
	if err := s.audit.write(env.Request.RequestID, "validated", r.URL.Path, env.Request.ProjectName); err != nil {
		writeError(w, http.StatusServiceUnavailable, env.Request.RequestID, "audit logging unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request_id": env.Request.RequestID, "valid": true, "dry_run": true, "plan": plan})
}

func boundedIdentifier(value string) bool {
	if len(value) < 1 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == ':' || r == '-') {
			return false
		}
	}
	return true
}
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeError(w, http.StatusMethodNotAllowed, "", "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "dry_run": true})
}
func (s *Server) validate(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeError(w, http.StatusMethodNotAllowed, "", "method not allowed")
		return
	}
	if r.ContentLength > 64<<10 {
		writeError(w, http.StatusRequestEntityTooLarge, "", "request too large")
		return
	}
	var req executor.DeploymentRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "", "invalid JSON request")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, req.RequestID, "exactly one JSON object is required")
		return
	}
	if req.RequestID == "" {
		req.RequestID = r.Header.Get("X-Request-ID")
	}
	plan, err := s.Executor.Validate(req)
	if err != nil {
		if auditErr := s.audit.write(req.RequestID, "rejected", r.URL.Path, err.Error()); auditErr != nil {
			writeError(w, http.StatusServiceUnavailable, req.RequestID, "audit logging unavailable")
			return
		}
		writeError(w, http.StatusBadRequest, req.RequestID, err.Error())
		return
	}
	if auditErr := s.audit.write(req.RequestID, "validated", r.URL.Path, req.ProjectName); auditErr != nil {
		writeError(w, http.StatusServiceUnavailable, req.RequestID, "audit logging unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request_id": req.RequestID, "valid": true, "dry_run": true, "plan": plan})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, id, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "request_id": id})
}

type auditLogger struct {
	mu   sync.Mutex
	file *os.File
}

func newAudit(path string) (*auditLogger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("audit path is unsafe")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = f.Close()
		return nil, err
	}
	if info, err := os.Stat(path); err != nil {
		_ = f.Close()
		return nil, err
	} else if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		_ = f.Close()
		return nil, fmt.Errorf("audit file is not owned by executor")
	}
	return &auditLogger{file: f}, nil
}
func (a *auditLogger) write(id, event, route, detail string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := json.Marshal(map[string]any{"ts": time.Now().UTC().Format(time.RFC3339Nano), "request_id": id, "event": event, "route": route, "detail": detail})
	if err != nil {
		return err
	}
	if _, err = a.file.Write(append(b, '\n')); err != nil {
		return err
	}
	return a.file.Sync()
}

type peerConn struct {
	net.Conn
	creds auth.Credentials
}
type peerListener struct{ *net.UnixListener }

func (l *peerListener) Accept() (net.Conn, error) {
	c, err := l.UnixListener.Accept()
	if err != nil {
		return nil, err
	}
	cred, err := auth.PeerCredentials(c)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return &peerConn{Conn: c, creds: cred}, nil
}
func (s *Server) Serve(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.Config.SocketPath), 0750); err != nil {
		return err
	}
	if err := verifySocketDirectory(filepath.Dir(s.Config.SocketPath)); err != nil {
		return err
	}
	if err := prepareSocketPath(s.Config.SocketPath); err != nil {
		return err
	}
	raw, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.Config.SocketPath, Net: "unix"})
	if err != nil {
		return err
	}
	if err := os.Chmod(s.Config.SocketPath, 0660); err != nil {
		_ = raw.Close()
		return fmt.Errorf("set socket permissions: %w", err)
	}
	if err := verifySocketOwnership(s.Config.SocketPath); err != nil {
		_ = raw.Close()
		return err
	}
	socketInfo, _ := os.Lstat(s.Config.SocketPath)
	l := &peerListener{raw}
	h := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		if p, ok := c.(*peerConn); ok {
			return auth.WithCredentials(ctx, p.creds)
		}
		return ctx
	}}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = h.Shutdown(shutdownCtx)
		cancel()
		_ = raw.Close()
		removeOwnedSocket(s.Config.SocketPath, socketInfo)
	}()
	err = h.Serve(l)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func prepareSocketPath(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("executor socket path is a symlink")
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("executor socket path is not a socket")
	}
	if err := verifySocketOwnership(path); err != nil {
		return err
	}
	conn, dialErr := net.DialTimeout("unix", path, 200*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		return fmt.Errorf("another executor is already listening")
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return fmt.Errorf("existing socket cannot be proven stale: %w", dialErr)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove stale socket: %w", err)
	}
	return nil
}
func verifySocketOwnership(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("socket path is not a socket")
	}
	if info.Mode().Perm()&0007 != 0 {
		return fmt.Errorf("socket permissions are too broad")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("socket is not owned by executor")
	}
	return nil
}
func verifySocketDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || filepath.Clean(resolved) != filepath.Clean(path) {
		return fmt.Errorf("socket directory contains a symlink")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("socket directory is unsafe")
	}
	if info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("socket directory is writable by group or other")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("socket directory is not owned by executor")
	}
	return nil
}
func removeOwnedSocket(path string, expected os.FileInfo) {
	info, err := os.Lstat(path)
	if err != nil || expected == nil || !os.SameFile(info, expected) || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0007 != 0 {
		return
	}
	_ = os.Remove(path)
}
