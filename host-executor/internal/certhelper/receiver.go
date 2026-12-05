package certhelper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// Issuer is implemented by the privileged, staging-only certificate service.
// The receiver never accepts paths, Docker arguments or Nginx directives from callers.
type Issuer interface {
	Ensure(context.Context, string) (Result, error)
}

type Receiver struct {
	SigningKey     []byte
	AllowedDomains map[string]bool
	Replay         ReplayStore
	Issuer         Issuer
	Now            func() time.Time
}

func (s Receiver) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/certificates/issue" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		if s.Issuer == nil || len(s.SigningKey) < 32 || s.Now == nil {
			http.Error(w, `{"error":"helper unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		dec.DisallowUnknownFields()
		var a Authorization
		if dec.Decode(&a) != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		var extra any
		if dec.Decode(&extra) != io.EOF {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		if err := s.Replay.Consume(a, s.SigningKey, s.Now().UTC(), s.AllowedDomains); err != nil {
			http.Error(w, `{"error":"unauthorized or duplicate request"}`, http.StatusForbidden)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		result, err := s.Issuer.Ensure(ctx, a.Domain)
		if err != nil {
			http.Error(w, `{"error":"certificate issuance failed"}`, http.StatusBadGateway)
			return
		}
		if result.Domain != a.Domain {
			http.Error(w, `{"error":"certificate domain mismatch"}`, http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	})
}

// VerifyReceiverConfig checks that all security-sensitive dependencies are supplied.
func (s Receiver) VerifyReceiverConfig() error {
	if len(s.SigningKey) < 32 || len(s.AllowedDomains) == 0 || s.Issuer == nil || s.Now == nil || s.Replay.Directory == "" {
		return errors.New("incomplete certificate receiver configuration")
	}
	return nil
}
