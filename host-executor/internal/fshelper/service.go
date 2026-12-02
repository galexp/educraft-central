package fshelper

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/techknights/educraft360-central/host-executor/internal/auth"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type Service struct {
	Config  Config
	State   *store
	auditMu sync.Mutex
	audit   *os.File
	sem     chan struct{}
	rateMu  sync.Mutex
	rate    map[uint32][]time.Time
}

func New(c Config) (*Service, error) {
	if e := ValidateConfig(c); e != nil {
		return nil, e
	}
	if e := ownedDir(c.Root); e != nil {
		return nil, e
	}
	if err := secureParent(c.AuditPath); err != nil {
		return nil, err
	}
	if err := secureParent(c.StatePath); err != nil {
		return nil, err
	}
	if err := secureParent(c.SocketPath); err != nil {
		return nil, err
	}
	af, err := openSecureAudit(c.AuditPath)
	if err != nil {
		return nil, err
	}
	if err = af.Chmod(0600); err != nil {
		_ = af.Close()
		return nil, err
	}
	if i, e := os.Lstat(c.AuditPath); e != nil || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0077 != 0 {
		_ = af.Close()
		return nil, fmt.Errorf("audit path is unsafe")
	}
	st := &store{path: c.StatePath}
	if e := st.recover(); e != nil {
		_ = af.Close()
		return nil, e
	}
	return &Service{Config: c, State: st, audit: af, sem: make(chan struct{}, c.MaxConcurrent), rate: make(map[uint32][]time.Time)}, nil
}
func (s *Service) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/v1/filesystem/prepare", s.handle)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred, ok := auth.CredentialsFromContext(r.Context())
		if !ok || !Authorized(r.Context(), s.Config) {
			write(w, 403, map[string]any{"error": "forbidden"})
			return
		}
		if !s.admit(cred.UID) {
			write(w, 429, map[string]any{"error": "rate or capacity limit"})
			return
		}
		defer func() { <-s.sem }()
		_ = cred
		m.ServeHTTP(w, r)
	})
}
func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		write(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	dec.DisallowUnknownFields()
	var req Request
	if e := dec.Decode(&req); e != nil {
		write(w, 400, map[string]any{"error": "invalid request"})
		return
	}
	var extra any
	if e := dec.Decode(&extra); e != io.EOF {
		write(w, 400, map[string]any{"error": "trailing JSON"})
		return
	}
	if e := Verify(req, s.Config); e != nil {
		if s.auditEvent(req, "rejected") != nil {
			write(w, 503, map[string]any{"error": "audit unavailable"})
			return
		}
		write(w, 400, map[string]any{"error": e.Error()})
		return
	}
	unlock, le := s.State.lockSchool(req.ProjectName)
	if le != nil {
		write(w, 503, map[string]any{"error": "school busy"})
		return
	}
	defer unlock()
	if replay, e := s.State.begin(req); e != nil {
		if s.auditEvent(req, "replay_rejected") != nil {
			write(w, 503, map[string]any{"error": "audit unavailable"})
			return
		}
		write(w, 409, map[string]any{"error": e.Error()})
		return
	} else if replay {
		write(w, 200, Response{RequestID: req.Nonce, Valid: true, DryRun: true, State: "completed", DeploymentDir: filepath.Join(s.Config.Root, req.ProjectName)})
		return
	}
	var path string
	var e error
	if req.AuthorizedOperation == "prepare_school_directory" {
		path, e = Prepare(s.Config.Root, req.ProjectName)
	} else if req.AuthorizedOperation == "rollback_school_directory" {
		e = Rollback(s.Config.Root, req.ProjectName)
		path = filepath.Join(s.Config.Root, req.ProjectName)
	} else {
		path, e = WriteManaged(s.Config.Root, req.ProjectName, req.FileName, req.Content)
	}
	if e != nil {
		if s.auditEvent(req, "failed") != nil {
			write(w, 503, map[string]any{"error": "audit unavailable"})
			return
		}
		if s.State.update(req.Nonce, "failed") != nil {
			write(w, 503, map[string]any{"error": "state unavailable"})
			return
		}
		write(w, 400, map[string]any{"error": "filesystem operation failed"})
		return
	}
	if e = s.State.update(req.Nonce, "completed"); e != nil {
		write(w, 500, map[string]any{"error": "state update failed"})
		return
	}
	if e = s.auditEvent(req, "completed"); e != nil {
		write(w, 500, map[string]any{"error": "audit unavailable"})
		return
	}
	write(w, 200, Response{RequestID: req.Nonce, Valid: true, DryRun: true, State: "completed", DeploymentDir: path})
}
func (s *Service) admit(uid uint32) bool {
	select {
	case s.sem <- struct{}{}:
	default:
		return false
	}
	now := time.Now()
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	cut := now.Add(-time.Minute)
	xs := s.rate[uid]
	j := 0
	for _, t := range xs {
		if t.After(cut) {
			xs[j] = t
			j++
		}
	}
	if j >= s.Config.MaxPerMinute {
		<-s.sem
		return false
	}
	s.rate[uid] = append(xs[:j], now)
	return true
}
func (s *Service) auditEvent(r Request, event string) error {
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	b, _ := json.Marshal(map[string]any{"time": time.Now().UTC(), "event": event, "nonce": auditValue(r.Nonce), "operation": auditValue(r.AuthorizedOperation), "project": auditValue(r.ProjectName)})
	if _, e := s.audit.Write(append(b, '\n')); e != nil {
		return e
	}
	return s.audit.Sync()
}
func auditValue(v string) string {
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
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type peerConn struct {
	net.Conn
	cred auth.Credentials
}
type peerListener struct{ *net.UnixListener }

func (l *peerListener) Accept() (net.Conn, error) {
	c, e := l.UnixListener.Accept()
	if e != nil {
		return nil, e
	}
	cred, e := auth.PeerCredentials(c)
	if e != nil {
		_ = c.Close()
		return nil, e
	}
	return &peerConn{Conn: c, cred: cred}, nil
}
func (s *Service) Serve(ctx context.Context) error {
	if e := os.MkdirAll(filepath.Dir(s.Config.SocketPath), 0750); e != nil {
		return e
	}
	if info, e := os.Lstat(s.Config.SocketPath); e == nil {
		if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0007 != 0 {
			return fmt.Errorf("socket path is unsafe")
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
			return fmt.Errorf("socket ownership is unsafe")
		}
		if c, e := net.DialTimeout("unix", s.Config.SocketPath, 200*time.Millisecond); e == nil {
			_ = c.Close()
			return fmt.Errorf("another helper is listening")
		}
		if e := os.Remove(s.Config.SocketPath); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	raw, e := net.ListenUnix("unix", &net.UnixAddr{Name: s.Config.SocketPath, Net: "unix"})
	if e != nil {
		return e
	}
	if e = os.Chmod(s.Config.SocketPath, 0660); e != nil {
		return e
	}
	if info, e := os.Lstat(s.Config.SocketPath); e != nil || info.Mode().Perm() != 0660 {
		return fmt.Errorf("socket permissions could not be verified")
	}
	l := &peerListener{raw}
	h := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := r.Context().Value(peerKey{}).(auth.Credentials); ok {
			r = r.WithContext(auth.WithCredentials(r.Context(), p))
		}
		s.Handler().ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	h.ConnContext = func(c context.Context, n net.Conn) context.Context {
		if p, ok := n.(*peerConn); ok {
			return context.WithValue(c, peerKey{}, p.cred)
		}
		return c
	}
	go func() {
		<-ctx.Done()
		x, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = h.Shutdown(x)
		cancel()
		_ = raw.Close()
	}()
	e = h.Serve(l)
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}

type peerKey struct{}
