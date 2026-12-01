package infra

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type HTTPHealth struct{ Client *http.Client }

func (h HTTPHealth) Check(ctx context.Context, endpoint string) error {
	if !strings.HasPrefix(endpoint, "https://") {
		return fmt.Errorf("health endpoint must use HTTPS")
	}
	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 400 {
		return fmt.Errorf("health endpoint returned %s", res.Status)
	}
	return nil
}

type DisabledCertificates struct{}

func (DisabledCertificates) Ensure(context.Context, string) error {
	return fmt.Errorf("certificate issuance adapter is disabled in this build")
}
