package dbhelper

import (
	"context"
	"database/sql"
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
	db      *sql.DB
	audit   *os.File
	auditMu sync.Mutex
	sem     chan struct{}
	rateMu  sync.Mutex
	rate    map[uint32][]time.Time
}

func New(c Config) (*Service, error) {
	if e := ValidateConfig(c); e != nil {
		return nil, e
	}
	if e := secureParent(c.AuditPath); e != nil {
		return nil, e
	}
	if e := secureParent(c.StatePath); e != nil {
		return nil, e
	}
	if e := secureParent(c.SocketPath); e != nil {
		return nil, e
	}
	af, e := openSecureAudit(c.AuditPath)
	if e != nil {
		return nil, e
	}
	if e = af.Chmod(0600); e != nil {
		af.Close()
		return nil, e
	}
	if i, e := os.Lstat(c.AuditPath); e != nil || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0077 != 0 {
		_ = af.Close()
		return nil, fmt.Errorf("audit path is unsafe")
	}
	st := &store{path: c.StatePath}
	if e = st.recover(); e != nil {
		af.Close()
		return nil, e
	}
	s := &Service{Config: c, State: st, audit: af, sem: make(chan struct{}, c.MaxConcurrent), rate: make(map[uint32][]time.Time)}
	if c.ApplyEnabled {
		s.db, e = sql.Open("mysql", c.DSN)
		if e != nil {
			af.Close()
			return nil, e
		}
		s.db.SetConnMaxLifetime(5 * time.Minute)
		s.db.SetMaxOpenConns(2)
		s.db.SetMaxIdleConns(1)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		e = s.db.PingContext(ctx)
		cancel()
		if e != nil {
			s.db.Close()
			af.Close()
			return nil, e
		}
	}
	return s, nil
}
func (s *Service) Close() error {
	var first error
	if s.db != nil {
		if e := s.db.Close(); e != nil {
			first = e
		}
	}
	if s.audit != nil {
		if e := s.audit.Close(); first == nil {
			first = e
		}
	}
	return first
}
func (s *Service) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/v1/database/provision", s.handle)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred, ok := auth.CredentialsFromContext(r.Context())
		if !ok || !Authorized(r.Context(), s.Config) {
			write(w, 403, map[string]string{"error": "forbidden"})
			return
		}
		if !s.admit(cred.UID) {
			write(w, 429, map[string]string{"error": "rate or capacity limit"})
			return
		}
		defer func() { <-s.sem }()
		m.ServeHTTP(w, r)
	})
}
func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		write(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	if !s.Config.ApplyEnabled {
		write(w, 503, map[string]string{"error": "database apply disabled"})
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	var req Request
	if e := dec.Decode(&req); e != nil {
		write(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	var extra any
	if e := dec.Decode(&extra); e != io.EOF {
		write(w, 400, map[string]string{"error": "trailing JSON"})
		return
	}
	if e := Verify(req, s.Config); e != nil {
		if s.auditEvent(req, "rejected") != nil {
			write(w, 503, map[string]string{"error": "audit unavailable"})
			return
		}
		write(w, 400, map[string]string{"error": e.Error()})
		return
	}
	unlock, e := s.State.lockSchool(req.SchoolSlug)
	if e != nil {
		write(w, 503, map[string]string{"error": "school busy"})
		return
	}
	defer unlock()
	replay, e := s.State.begin(req)
	if e != nil {
		if s.auditEvent(req, "replay_rejected") != nil {
			write(w, 503, map[string]string{"error": "audit unavailable"})
			return
		}
		write(w, 409, map[string]string{"error": e.Error()})
		return
	}
	rec := &Record{SchoolSlug: req.SchoolSlug, PlanHash: req.PlanHash, Nonce: req.Nonce}
	if replay {
		existing, fe := s.State.find(req)
		if fe != nil || existing == nil {
			write(w, 503, map[string]string{"error": "state unavailable"})
			return
		}
		if existing.State == "completed" {
			write(w, 200, Response{RequestID: req.Nonce, Valid: true, State: "completed", DatabaseName: existing.DatabaseName, Username: existing.Username, CredentialRef: existing.CredentialRef})
			return
		}
		rec = existing
	}
	operationNonce := rec.Nonce
	progress := func(x *Record) error { return s.State.update(operationNonce, x.State, func(dst *Record) { *dst = *x }) }
	e = provision(r.Context(), s.db, req, rec, s.Config.CredentialHandoff, progress)
	if e != nil {
		if s.auditEvent(req, "failed") != nil {
			write(w, 503, map[string]string{"error": "audit unavailable"})
			return
		}
		if s.State.update(operationNonce, "failed", nil) != nil {
			write(w, 503, map[string]string{"error": "state unavailable"})
			return
		}
		write(w, 400, map[string]string{"error": "database provisioning failed"})
		return
	}
	if e = s.State.update(operationNonce, "completed", func(dst *Record) { *dst = *rec; dst.State = "completed" }); e != nil {
		write(w, 503, map[string]string{"error": "state unavailable"})
		return
	}
	if e = s.auditEvent(req, "completed"); e != nil {
		write(w, 503, map[string]string{"error": "audit unavailable"})
		return
	}
	dbName, user, _ := DerivedIdentifiers(req.SchoolSlug)
	write(w, 200, Response{RequestID: req.Nonce, Valid: true, State: "completed", DatabaseName: dbName, Username: user, CredentialRef: rec.CredentialRef})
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
	b, _ := json.Marshal(map[string]any{"time": time.Now().UTC(), "event": event, "nonce": auditValue(r.Nonce), "operation": auditValue(r.AuthorizedOperation), "school": auditValue(r.SchoolSlug)})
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
		c.Close()
		return nil, e
	}
	return &peerConn{c, cred}, nil
}
func (s *Service) Serve(ctx context.Context) error {
	if e := os.MkdirAll(filepath.Dir(s.Config.SocketPath), 0750); e != nil {
		return e
	}
	if i, e := os.Lstat(s.Config.SocketPath); e == nil {
		if i.Mode()&os.ModeSymlink != 0 || i.Mode()&os.ModeSocket == 0 || i.Mode().Perm()&0007 != 0 {
			return fmt.Errorf("socket path is unsafe")
		}
		if st, ok := i.Sys().(*syscall.Stat_t); ok && uint64(st.Uid) != uint64(os.Geteuid()) {
			return fmt.Errorf("socket ownership is unsafe")
		}
		if c, e := net.DialTimeout("unix", s.Config.SocketPath, 200*time.Millisecond); e == nil {
			c.Close()
			return fmt.Errorf("another helper is listening")
		}
		if e = os.Remove(s.Config.SocketPath); e != nil {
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
		raw.Close()
		return e
	}
	l := &peerListener{raw}
	h := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := r.Context().Value(peerKey{}).(auth.Credentials); ok {
			r = r.WithContext(auth.WithCredentials(r.Context(), p))
		}
		s.Handler().ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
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
		raw.Close()
	}()
	e = h.Serve(l)
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}

type peerKey struct{}
