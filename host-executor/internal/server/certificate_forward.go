package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/certhelper"
	"github.com/techknights/educraft360-central/host-executor/internal/config"
	"github.com/techknights/educraft360-central/host-executor/internal/dbhelper"
)

type certificateForwarder struct {
	key    []byte
	keyID  string
	client *http.Client
}

func newCertificateForwarder(c config.Config) (*certificateForwarder, error) {
	if len(c.CertificateSigningKey) < 32 || !safeDockerKeyID(c.CertificateSigningKeyID) || !filepath.IsAbs(c.CertificateHelperSocket) || c.CertificateHelperSocket == "" {
		return nil, fmt.Errorf("incomplete certificate helper configuration")
	}
	i, err := os.Lstat(c.CertificateHelperSocket)
	if err != nil || i.Mode()&os.ModeSymlink != 0 || i.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("certificate helper endpoint is not a Unix socket")
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", c.CertificateHelperSocket)
	}}
	return &certificateForwarder{key: []byte(c.CertificateSigningKey), keyID: c.CertificateSigningKeyID, client: &http.Client{Transport: tr, Timeout: 190 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (s *Server) certificateIssue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "", "method not allowed")
		return
	}
	if s.certificate == nil {
		writeError(w, 503, "", "certificate helper not configured")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	var in certificateValidateRequest
	if dec.Decode(&in) != nil {
		writeError(w, 400, "", "invalid certificate request")
		return
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		writeError(w, 400, "", "trailing JSON")
		return
	}
	if _, _, err := dbhelper.DerivedIdentifiers(in.SchoolSlug); err != nil || !s.Config.AuthorizedProjects["educraft-school-"+in.SchoolSlug] || in.Domain != in.SchoolSlug+".educraft360.com" {
		writeError(w, 403, "", "school is not authorized")
		return
	}
	allowed := map[string]bool{in.Domain: true}
	if err := certhelper.ValidateDomain(in.Domain, allowed); err != nil {
		writeError(w, 400, "", "invalid domain")
		return
	}
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		writeError(w, 500, "", "nonce generation failed")
		return
	}
	now := time.Now().UTC()
	a, err := certhelper.SignAuthorization(certhelper.Authorization{Version: 1, Operation: "issue_school_certificate", SchoolSlug: in.SchoolSlug, Domain: in.Domain, Nonce: hex.EncodeToString(nonce), ExpiresAt: now.Add(2 * time.Minute), KeyID: s.certificate.keyID}, s.certificate.key, now, allowed)
	if err != nil {
		writeError(w, 500, "", "certificate authorization failed")
		return
	}
	body, _ := json.Marshal(a)
	ctx, cancel := context.WithTimeout(r.Context(), 185*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://cert-helper/v1/certificates/issue", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := s.certificate.client.Do(req)
	if err != nil {
		writeError(w, 502, "", "certificate helper unavailable")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		writeError(w, 502, "", "certificate helper rejected request")
		return
	}
	var got certhelper.Result
	reader := io.LimitReader(res.Body, 8<<10)
	if json.NewDecoder(reader).Decode(&got) != nil || got.Domain != in.Domain {
		writeError(w, 502, "", "invalid certificate helper response")
		return
	}
	writeJSON(w, 200, got)
}
