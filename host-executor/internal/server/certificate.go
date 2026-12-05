package server

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/techknights/educraft360-central/host-executor/internal/certhelper"
	"github.com/techknights/educraft360-central/host-executor/internal/dbhelper"
)

// certificateValidate is deliberately read-only. A separate authenticated
// privileged helper is required before certificate issuance can be enabled.
type certificateValidateRequest struct {
	SchoolSlug string `json:"school_slug"`
	Domain     string `json:"domain"`
}

func (s *Server) certificateValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "", "method not allowed")
		return
	}
	var in certificateValidateRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "", "invalid certificate request")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "", "trailing JSON")
		return
	}
	if _, _, err := dbhelper.DerivedIdentifiers(in.SchoolSlug); err != nil || !s.Config.AuthorizedProjects["educraft-school-"+in.SchoolSlug] {
		writeError(w, http.StatusForbidden, "", "school is not authorized")
		return
	}
	expected := in.SchoolSlug + ".educraft360.com"
	if in.Domain != expected {
		writeError(w, http.StatusForbidden, "", "domain does not match authorized school")
		return
	}
	allowed := map[string]bool{expected: true}
	if err := certhelper.ValidateDomain(in.Domain, allowed); err != nil {
		writeError(w, http.StatusBadRequest, "", "invalid certificate domain")
		return
	}
	config, err := certhelper.ChallengeServerConfig(in.Domain, allowed)
	if err != nil {
		writeError(w, http.StatusBadRequest, "", "invalid challenge configuration")
		return
	}
	filename, err := certhelper.ChallengeConfigFilename(in.Domain, allowed)
	if err != nil {
		writeError(w, http.StatusBadRequest, "", "invalid challenge filename")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": true, "dry_run": true, "domain": in.Domain, "challenge_filename": filename, "challenge_config": config})
}
