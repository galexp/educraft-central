package main

import "net/http"

type deploymentBlocker struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
	Action string `json:"action"`
}

// These capabilities have no verified production implementation yet. Neither
// approval nor an environment flag is evidence that they are available.
func deploymentBlockers() []deploymentBlocker {
	return []deploymentBlocker{
		{"execution_unverified", "Production execution and rootless isolation are not verified.", "Complete independent coexistence and capacity verification."},
		{"credentials_incomplete", "Protected credential delivery to the application is incomplete.", "Verify school ownership, secret delivery and rootless file access."},
		{"connectivity_incomplete", "Authenticated MySQL and Redis connectivity is unavailable.", "Complete restricted egress and application authentication checks."},
		{"domain_tls_incomplete", "Gateway and certificate automation are incomplete.", "Verify domain ownership, gateway reachability and certificate lifecycle."},
		{"installation_incomplete", "Laravel initialization and onboarding evidence are unavailable.", "Integrate the school installer and verified application health."},
	}
}
func (s *Server) deploymentPrerequisites(w http.ResponseWriter, r *http.Request) {
	reply(w, 200, map[string]any{"eligible": false, "status": "deployment_blocked", "blockers": deploymentBlockers(), "evidence": "implementation_review", "host_preflight": "unavailable"})
}
func (s *Server) denyBlockedDeployment(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusConflict, map[string]any{"error": "Deployment Blocked", "blockers": deploymentBlockers()})
}
