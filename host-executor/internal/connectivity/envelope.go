package connectivity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

const envelopeDomain = "educraft360-host-executor/v1/connectivity-operation-envelope"

func SignEnvelope(e OperationEnvelope, key []byte) (OperationEnvelope, error) {
	e.Signature = ""
	b, err := json.Marshal(e)
	if err != nil {
		return e, err
	}
	m := hmac.New(sha256.New, key)
	_, _ = m.Write(append([]byte(envelopeDomain+"\n"), b...))
	e.Signature = hex.EncodeToString(m.Sum(nil))
	return e, nil
}

func VerifyEnvelope(e OperationEnvelope, p Policy, key []byte, keyID string, now time.Time) error {
	if len(key) == 0 || !token(keyID) || e.Version != 1 || !allowedOperations[e.Operation] || !token(e.Nonce) || !token(e.IdempotencyKey) || e.ExpiresAt.IsZero() || now.After(e.ExpiresAt) || e.ExpiresAt.After(now.Add(15*time.Minute)) || e.KeyID != keyID {
		return fmt.Errorf("invalid or expired connectivity envelope")
	}
	if e.Identity != e.Plan.Identity {
		return fmt.Errorf("envelope school identity mismatch")
	}
	hash, err := CanonicalPlanHash(e.Plan)
	if err != nil || e.PlanHash != hash {
		return fmt.Errorf("connectivity plan hash mismatch")
	}
	if e.Plan.Gateway.Owner.PlanHash != hash {
		return fmt.Errorf("ownership plan hash mismatch")
	}
	signed := e
	sig := signed.Signature
	signed.Signature = ""
	b, err := json.Marshal(signed)
	if err != nil {
		return err
	}
	m := hmac.New(sha256.New, key)
	_, _ = m.Write(append([]byte(envelopeDomain+"\n"), b...))
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(hex.EncodeToString(m.Sum(nil)))) {
		return fmt.Errorf("invalid connectivity signature")
	}
	return ValidatePlan(e.Plan, p)
}

func DecodeEnvelope(data []byte) (OperationEnvelope, error) {
	if len(data) > 128<<10 {
		return OperationEnvelope{}, fmt.Errorf("connectivity envelope too large")
	}
	if !utf8.Valid(data) || hasDuplicateJSONKeys(data) != nil {
		return OperationEnvelope{}, fmt.Errorf("invalid or duplicate JSON fields")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var e OperationEnvelope
	if err := dec.Decode(&e); err != nil {
		return e, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return OperationEnvelope{}, fmt.Errorf("trailing JSON")
	}
	return e, nil
}
