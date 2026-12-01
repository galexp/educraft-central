package central

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	BaseURL, Identity, Secret string
	HTTP                      *http.Client
}
type Job struct {
	JobID            string    `json:"job_id"`
	SchoolID         string    `json:"school_id"`
	SchoolName       string    `json:"school_name"`
	SchoolCode       string    `json:"school_code"`
	Domain           string    `json:"domain"`
	DeploymentSlug   string    `json:"deployment_slug"`
	DeploymentTarget string    `json:"deployment_target"`
	AppImage         string    `json:"app_image"`
	WebImage         string    `json:"web_image"`
	CorrelationID    string    `json:"correlation_id"`
	IdempotencyKey   string    `json:"idempotency_key"`
	AttemptCount     int       `json:"attempt_count"`
	LeaseToken       string    `json:"lease_token"`
	LeaseExpiresAt   time.Time `json:"lease_expires_at"`
}
type ErrorResponse struct {
	Error string `json:"error"`
}

func (c *Client) request(ctx context.Context, method, path string, payload any, response any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return err
	}
	relative, err := url.Parse(path)
	if err != nil {
		return err
	}
	target := base.ResolveReference(relative)
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	timestamp := fmt.Sprintf("%d", time.Now().Unix())
	nonce := fmt.Sprintf("%d-%x", time.Now().UnixNano(), sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano()))))
	signature := sign(c.Secret, method, target.EscapedPath(), target.RawQuery, timestamp, nonce, body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Provisioner-Id", c.Identity)
	req.Header.Set("X-Provisioner-Timestamp", timestamp)
	req.Header.Set("X-Provisioner-Nonce", nonce)
	req.Header.Set("X-Provisioner-Signature", signature)
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode == http.StatusNoContent {
		return nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var apiErr ErrorResponse
		_ = json.Unmarshal(data, &apiErr)
		if apiErr.Error == "" {
			apiErr.Error = string(data)
		}
		return fmt.Errorf("central %s: %s", res.Status, apiErr.Error)
	}
	if response == nil {
		return nil
	}
	return json.Unmarshal(data, response)
}
func sign(secret, method, path, query, timestamp, nonce string, body []byte) string {
	sum := sha256.Sum256(body)
	canonical := strings.Join([]string{method, path, query, timestamp, nonce, hex.EncodeToString(sum[:])}, "\n")
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (c *Client) Claim(ctx context.Context) (*Job, error) {
	var job Job
	err := c.request(ctx, http.MethodPost, "/provisioner/jobs/claim", map[string]any{}, &job)
	if err != nil {
		if strings.Contains(err.Error(), "204") {
			return nil, nil
		}
		return nil, err
	}
	if job.JobID == "" {
		return nil, nil
	}
	return &job, nil
}
func (c *Client) Heartbeat(ctx context.Context, job *Job) error {
	return c.request(ctx, http.MethodPost, "/provisioner/jobs/"+url.PathEscape(job.JobID)+"/heartbeat", map[string]string{"lease_token": job.LeaseToken}, nil)
}
func (c *Client) Step(ctx context.Context, job *Job, step, status, message string) error {
	return c.request(ctx, http.MethodPost, "/provisioner/jobs/"+url.PathEscape(job.JobID)+"/steps", map[string]string{"lease_token": job.LeaseToken, "step": step, "status": status, "message": message}, nil)
}
func (c *Client) Complete(ctx context.Context, job *Job) error {
	return c.request(ctx, http.MethodPost, "/provisioner/jobs/"+url.PathEscape(job.JobID)+"/complete", map[string]string{"lease_token": job.LeaseToken}, nil)
}
func (c *Client) Fail(ctx context.Context, job *Job, code, message string) error {
	return c.request(ctx, http.MethodPost, "/provisioner/jobs/"+url.PathEscape(job.JobID)+"/fail", map[string]string{"lease_token": job.LeaseToken, "error_code": code, "message": message}, nil)
}
