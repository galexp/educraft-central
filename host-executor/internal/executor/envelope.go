package executor

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const envelopeDomain = "educraft360-host-executor/v1/operation-envelope"

type OperationEnvelope struct {
	Version             int               `json:"version"`
	Nonce               string            `json:"nonce"`
	ExpiresAt           time.Time         `json:"expires_at"`
	AuthorizedOperation string            `json:"authorized_operation"`
	PlanHash            string            `json:"plan_hash"`
	Request             DeploymentRequest `json:"request"`
	Signature           string            `json:"signature"`
	KeyID               string            `json:"key_id"`
}

func PlanHash(req DeploymentRequest) (string, error) { return canonicalPlanHash(req) }
func SignEnvelope(env OperationEnvelope, key []byte) (OperationEnvelope, error) {
	env.Signature = ""
	b, e := signingBytes(env)
	if e != nil {
		return env, e
	}
	h := hmac.New(sha256.New, key)
	_, _ = h.Write(b)
	env.Signature = hex.EncodeToString(h.Sum(nil))
	return env, nil
}
func (e *Executor) ValidateEnvelope(env OperationEnvelope) (DeploymentPlan, error) {
	if len(e.Config.OperationSigningKey) == 0 {
		return DeploymentPlan{}, fmt.Errorf("operation signing key is not configured")
	}
	now := time.Now().UTC()
	keyID := e.Config.OperationSigningKeyID
	if keyID == "" {
		keyID = "active"
	}
	if env.Version != 1 || env.KeyID != keyID || !safeIdentifier(env.Nonce) || env.AuthorizedOperation != "validate_deployment" || env.ExpiresAt.IsZero() || now.After(env.ExpiresAt) || env.ExpiresAt.After(now.Add(15*time.Minute)) {
		return DeploymentPlan{}, fmt.Errorf("invalid or expired operation envelope")
	}
	hash, err := canonicalPlanHash(env.Request)
	if err != nil {
		return DeploymentPlan{}, err
	}
	if env.PlanHash != hash {
		return DeploymentPlan{}, fmt.Errorf("operation plan hash mismatch")
	}
	signed := env
	sig := signed.Signature
	signed.Signature = ""
	b, _ := signingBytes(signed)
	mac := hmac.New(sha256.New, []byte(e.Config.OperationSigningKey))
	_, _ = mac.Write(b)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected)) {
		return DeploymentPlan{}, fmt.Errorf("invalid operation signature")
	}
	return e.validate(env.Request, env.Nonce)
}

func signingBytes(env OperationEnvelope) ([]byte, error) {
	b, e := json.Marshal(env)
	if e != nil {
		return nil, e
	}
	return append([]byte(envelopeDomain+"\n"), b...), nil
}
