package infra

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// CertificateHelper calls the privileged, HMAC-authenticated certificate daemon.
// It is intentionally not wired into apply mode until all other host adapters
// and the privileged daemon have been reviewed and deployed.
type CertificateHelper struct {
	Socket, KeyID, CertRoot string
	SigningKey              []byte
	Client                  *http.Client
}

type certificateRequest struct {
	Version    int       `json:"version"`
	Operation  string    `json:"operation"`
	SchoolSlug string    `json:"school_slug"`
	Domain     string    `json:"domain"`
	Nonce      string    `json:"nonce"`
	ExpiresAt  time.Time `json:"expires_at"`
	KeyID      string    `json:"key_id"`
	Signature  string    `json:"signature"`
}

func schoolSlug(domain string) (string, error) {
	if !strings.HasSuffix(domain, ".educraft360.com") {
		return "", errors.New("unsupported certificate domain")
	}
	slug := strings.TrimSuffix(domain, ".educraft360.com")
	if len(slug) < 1 || len(slug) > 63 || slug[0] == '-' || slug[len(slug)-1] == '-' {
		return "", errors.New("invalid school slug")
	}
	for _, c := range slug {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return "", errors.New("invalid school slug")
		}
	}
	return slug, nil
}
func (c CertificateHelper) Ensure(ctx context.Context, domain string) error {
	slug, err := schoolSlug(domain)
	if err != nil {
		return err
	}
	if len(c.SigningKey) < 32 || c.KeyID == "" || !filepath.IsAbs(c.Socket) {
		return errors.New("certificate helper not configured")
	}
	var nonce [24]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	a := certificateRequest{Version: 1, Operation: "issue_school_certificate", SchoolSlug: slug, Domain: domain, Nonce: hex.EncodeToString(nonce[:]), ExpiresAt: time.Now().UTC().Add(time.Minute), KeyID: c.KeyID}
	payload := fmt.Sprintf("%d\n%s\n%s\n%s\n%s\n%d\n%s", a.Version, a.Operation, a.SchoolSlug, a.Domain, a.Nonce, a.ExpiresAt.Unix(), a.KeyID)
	mac := hmac.New(sha256.New, c.SigningKey)
	_, _ = mac.Write([]byte(payload))
	a.Signature = hex.EncodeToString(mac.Sum(nil))
	body, _ := json.Marshal(a)
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 3*time.Minute + 10*time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
		}}}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/certificates/issue", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("certificate helper request: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("certificate helper returned HTTP %d", res.StatusCode)
	}
	var result struct {
		Domain   string
		CertFile string
		KeyFile  string
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, 4096))
	if err = dec.Decode(&result); err != nil {
		return err
	}
	if result.Domain != domain {
		return errors.New("certificate helper returned wrong domain")
	}
	return nil
}
func (c CertificateHelper) Paths(domain string) (string, string, error) {
	if _, err := schoolSlug(domain); err != nil {
		return "", "", err
	}
	return ValidateLetsEncryptPaths(c.CertRoot, domain)
}

// Verify checks the leaf hostname, chain against system roots, and private-key
// match in the trusted host context. Never disable TLS chain verification.
func (c CertificateHelper) Verify(ctx context.Context, domain, certFile, keyFile string) error {
	expectedCert, expectedKey, err := c.Paths(domain)
	if err != nil {
		return err
	}
	if certFile != expectedCert || keyFile != expectedKey {
		return errors.New("unexpected certificate paths")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(c.CertRoot, "live", domain, "fullchain.pem"), filepath.Join(c.CertRoot, "live", domain, "privkey.pem"))
	if err != nil {
		return err
	}
	if len(pair.Certificate) == 0 {
		return errors.New("empty certificate chain")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	if err = leaf.VerifyHostname(domain); err != nil {
		return err
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return err
	}
	intermediates := x509.NewCertPool()
	for _, raw := range pair.Certificate[1:] {
		crt, e := x509.ParseCertificate(raw)
		if e != nil {
			return e
		}
		intermediates.AddCert(crt)
	}
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: domain, Roots: roots, Intermediates: intermediates, CurrentTime: time.Now()})
	return err
}

var _ CertificateVerifier = CertificateHelper{}
