package dockerhelper

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

const envelopeDomain = "educraft360-host-executor/v1/docker-operation-envelope"

func SignEnvelope(e DockerOperationEnvelope, key []byte) (DockerOperationEnvelope, error) {
	e.Signature = ""
	b, err := signingBytes(e)
	if err != nil {
		return e, err
	}
	m := hmac.New(sha256.New, key)
	_, _ = m.Write(b)
	e.Signature = hex.EncodeToString(m.Sum(nil))
	return e, nil
}
func VerifyEnvelope(e DockerOperationEnvelope, p Policy, now time.Time) (DockerValidationResult, error) {
	if err := ValidatePolicy(p); err != nil {
		return DockerValidationResult{}, err
	}
	if e.Version != 1 || !safeMeta(e.Nonce) || !safeMeta(e.IdempotencyKey) || !approvedOperations[e.AuthorizedOperation] || e.ExpiresAt.IsZero() || now.After(e.ExpiresAt) || e.ExpiresAt.After(now.Add(15*time.Minute)) {
		return DockerValidationResult{}, fmt.Errorf("invalid or expired docker operation envelope")
	}
	if e.KeyID != p.SigningKeyID {
		return DockerValidationResult{}, fmt.Errorf("unexpected signing key id")
	}
	hash, err := CanonicalPlanHash(e.Plan)
	if err != nil {
		return DockerValidationResult{}, err
	}
	if e.PlanHash != hash {
		return DockerValidationResult{}, fmt.Errorf("docker plan hash mismatch")
	}
	signed := e
	sig := signed.Signature
	signed.Signature = ""
	b, _ := signingBytes(signed)
	m := hmac.New(sha256.New, []byte(p.SigningKey))
	_, _ = m.Write(b)
	expected := hex.EncodeToString(m.Sum(nil))
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected)) {
		return DockerValidationResult{}, fmt.Errorf("invalid docker operation signature")
	}
	return ValidatePlan(e.Plan, p)
}
func signingBytes(e DockerOperationEnvelope) ([]byte, error) {
	e.Signature = ""
	b, err := json.Marshal(e)
	return append([]byte(envelopeDomain+"\n"), b...), err
}
func safeMeta(v string) bool {
	if len(v) < 1 || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}
func DecodeEnvelope(data []byte) (DockerOperationEnvelope, error) {
	if len(data) > maxJSONBytes {
		return DockerOperationEnvelope{}, fmt.Errorf("envelope payload too large")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var e DockerOperationEnvelope
	if err := dec.Decode(&e); err != nil {
		return e, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return DockerOperationEnvelope{}, fmt.Errorf("trailing JSON")
	}
	return e, nil
}
