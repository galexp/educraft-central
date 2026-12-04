package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/techknights/educraft360-central/host-executor/internal/config"
)

func TestCertificateValidateAuthorization(t *testing.T) {
	s := &Server{Config: config.Config{AuthorizedProjects: map[string]bool{"educraft-school-alpha": true}}}
	cases := []struct {
		name, body string
		status     int
	}{
		{"authorized", `{"school_slug":"alpha","domain":"alpha.educraft360.com"}`, 200},
		{"unlisted", `{"school_slug":"beta","domain":"beta.educraft360.com"}`, 403},
		{"mismatched domain", `{"school_slug":"alpha","domain":"central.educraft360.com"}`, 403},
		{"invalid slug", `{"school_slug":"../alpha","domain":"../alpha.educraft360.com"}`, 403},
		{"unknown field", `{"school_slug":"alpha","domain":"alpha.educraft360.com","extra":1}`, 400},
		{"trailing json", `{"school_slug":"alpha","domain":"alpha.educraft360.com"} {}`, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/certificates/validate", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			s.certificateValidate(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if tc.status == 200 && !strings.Contains(rec.Body.String(), `"dry_run":true`) {
				t.Fatalf("missing dry run: %s", rec.Body.String())
			}
		})
	}
}
