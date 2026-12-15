package main

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

var manualDeploymentCheckOrder = []string{
	"setup", "runtime", "dns", "gateway", "https", "tenant_mapping", "database", "storage",
	"redis_queue", "ai_credentials", "isolation", "installer", "administrator_login", "application_health", "logs",
}

var manualSecretLikeNote = regexp.MustCompile(`(?i)(password|passwd|token|secret|api[_-]?key|authorization)\s*[:=]\s*(?:bearer\s+)?[^\s,;]+`)
var manualDNSHostname = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

func manualCheckViewRoles() []string             { return []string{"owner", "admin", "support"} }
func manualCheckEditRoles() []string             { return []string{"owner", "admin"} }
func manualNotesContainSecret(notes string) bool { return manualSecretLikeNote.MatchString(notes) }

func manualCheckDatabaseFailure(stage string, err error) string {
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		log.Printf("manual checklist database %s failed (SQLSTATE %s)", stage, postgresError.Code)
		if postgresError.Code == "42P01" {
			return "manual checklist storage is not initialized; the Central database migration must be applied"
		}
	} else {
		log.Printf("manual checklist database %s failed (%T)", stage, err)
	}
	return "manual verification could not be saved; check the Central API logs for the database error code"
}

func validManualDeploymentDomain(value string) bool {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Port() != "" || (parsed.Path != "" && parsed.Path != "/") {
		return false
	}
	host := strings.TrimSuffix(parsed.Hostname(), ".")
	return len(host) <= 253 && net.ParseIP(host) == nil && manualDNSHostname.MatchString(host)
}

func validManualDeploymentCheck(step string) bool {
	for _, allowed := range manualDeploymentCheckOrder {
		if step == allowed {
			return true
		}
	}
	return false
}

func manualCheckEvidenceRequired(step string) bool {
	switch step {
	case "tenant_mapping", "database", "storage", "redis_queue", "ai_credentials", "isolation":
		return true
	default:
		return false
	}
}

func defaultManualCheck(step string) (string, string) {
	if step == "tenant_mapping" || step == "isolation" {
		return "blocked", "No school-specific evidence has been recorded in Central. Keep this step blocked until the shared Laravel release provides and passes the documented verification."
	}
	return "pending", ""
}

func manualChecklistEditable(status string, hasApproval bool) bool {
	return hasApproval && (status == "approved" || status == "failed" || status == "awaiting_installation" || status == "active" || status == "manual_deployment")
}

func manualRuntimeAlignmentAllowed(status string) bool {
	return status == "pending_approval" || status == "approved" || status == "failed"
}

func manualCompletionAllowed(status string, hasApproval bool, completed, total int) bool {
	return manualChecklistEditable(status, hasApproval) && total == len(manualDeploymentCheckOrder) && completed == total
}

func (s *Server) manualDeploymentChecks(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if requestID == "" {
		fail(w, http.StatusBadRequest, "provisioning request id is required")
		return
	}
	var exists bool
	if err := s.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM provisioning_requests WHERE id=$1)`, requestID).Scan(&exists); err != nil || !exists {
		fail(w, http.StatusNotFound, "provisioning request not found")
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT c.step,c.status,c.notes,COALESCE(o.name,''),c.verified_at
		FROM provisioning_manual_checks c LEFT JOIN operators o ON o.id=c.verified_by
		WHERE c.provisioning_id=$1`, requestID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "manual deployment checks unavailable")
		return
	}
	defer rows.Close()
	checks := make(map[string]map[string]any, len(manualDeploymentCheckOrder))
	for rows.Next() {
		var step, status, notes, verifiedBy string
		var verifiedAt any
		if err := rows.Scan(&step, &status, &notes, &verifiedBy, &verifiedAt); err != nil {
			fail(w, http.StatusInternalServerError, "manual deployment checks unavailable")
			return
		}
		checks[step] = map[string]any{"step": step, "status": status, "notes": notes, "verified_by": verifiedBy, "verified_at": verifiedAt}
	}
	if rows.Err() != nil {
		fail(w, http.StatusInternalServerError, "manual deployment checks unavailable")
		return
	}
	items := make([]map[string]any, 0, len(manualDeploymentCheckOrder))
	for _, step := range manualDeploymentCheckOrder {
		if item, ok := checks[step]; ok {
			items = append(items, item)
		} else {
			status, reason := defaultManualCheck(step)
			items = append(items, map[string]any{"step": step, "status": status, "notes": "", "reason": reason, "verified_by": "", "verified_at": nil})
		}
	}
	reply(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) updateManualDeploymentCheck(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	step := strings.TrimSpace(r.PathValue("step"))
	if requestID == "" || !validManualDeploymentCheck(step) {
		fail(w, http.StatusBadRequest, "valid provisioning request and manual check are required")
		return
	}
	var input struct {
		Status string `json:"status"`
		Notes  string `json:"notes"`
	}
	if body(r, &input) != nil {
		fail(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	input.Status = strings.TrimSpace(input.Status)
	input.Notes = strings.TrimSpace(input.Notes)
	if input.Status != "pending" && input.Status != "completed" && input.Status != "blocked" {
		fail(w, http.StatusBadRequest, "invalid manual check status")
		return
	}
	if len(input.Notes) > 2000 {
		fail(w, http.StatusBadRequest, "manual check notes are limited to 2000 characters")
		return
	}
	if manualNotesContainSecret(input.Notes) {
		fail(w, http.StatusBadRequest, "remove credentials and secret values from operator notes")
		return
	}
	if input.Status == "blocked" && input.Notes == "" {
		fail(w, http.StatusBadRequest, "explain why this verification step is blocked")
		return
	}
	if input.Status == "completed" && manualCheckEvidenceRequired(step) && input.Notes == "" {
		fail(w, http.StatusBadRequest, "record sanitised verification evidence before completing this check")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, manualCheckDatabaseFailure("transaction start", err))
		return
	}
	defer tx.Rollback(r.Context())
	var status, approvedBy string
	if err = tx.QueryRow(r.Context(), `SELECT status,COALESCE(approved_by::text,'') FROM provisioning_requests WHERE id=$1 FOR UPDATE`, requestID).Scan(&status, &approvedBy); err != nil {
		fail(w, http.StatusNotFound, "provisioning request not found")
		return
	}
	if !manualChecklistEditable(status, approvedBy != "") {
		fail(w, http.StatusConflict, "deployment must be approved before recording manual verification")
		return
	}
	operator := actor(r)
	var verifiedBy any
	var verifiedAt any
	if input.Status == "completed" {
		verifiedBy = operator.ID
		verifiedAt = time.Now()
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO provisioning_manual_checks(provisioning_id,step,status,notes,verified_by,verified_at)
		VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT(provisioning_id,step) DO UPDATE SET status=EXCLUDED.status,notes=EXCLUDED.notes,
		verified_by=EXCLUDED.verified_by,verified_at=EXCLUDED.verified_at,updated_at=NOW()`, requestID, step, input.Status, input.Notes, verifiedBy, verifiedAt)
	if err != nil {
		fail(w, http.StatusInternalServerError, manualCheckDatabaseFailure("check upsert", err))
		return
	}
	if status == "manual_deployment" && input.Status != "completed" {
		if _, err = tx.Exec(r.Context(), `UPDATE provisioning_requests SET status='approved',updated_at=NOW() WHERE id=$1`, requestID); err != nil {
			fail(w, http.StatusInternalServerError, manualCheckDatabaseFailure("deployment reopen", err))
			return
		}
	}
	var verifiedByName string
	var savedVerifiedAt any
	if err = tx.QueryRow(r.Context(), `SELECT COALESCE(o.name,''),c.verified_at FROM provisioning_manual_checks c LEFT JOIN operators o ON o.id=c.verified_by WHERE c.provisioning_id=$1 AND c.step=$2`, requestID, step).Scan(&verifiedByName, &savedVerifiedAt); err != nil {
		fail(w, http.StatusInternalServerError, manualCheckDatabaseFailure("verification readback", err))
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		fail(w, http.StatusInternalServerError, manualCheckDatabaseFailure("transaction commit", err))
		return
	}
	details, _ := json.Marshal(map[string]string{"step": step, "status": input.Status})
	_, _ = s.db.Exec(r.Context(), `INSERT INTO audit_events(id,actor_id,action,entity_type,entity_id,details) VALUES($1,$2,'provisioning.manual_check.updated','provisioning_request',$3,$4::jsonb)`, id(), operator.ID, requestID, string(details))
	reply(w, http.StatusOK, map[string]any{"step": step, "status": input.Status, "notes": input.Notes, "verified_by": verifiedByName, "verified_at": savedVerifiedAt})
}
