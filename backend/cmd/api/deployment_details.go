package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var deploymentStepOrder = []string{"validated", "database_prepared", "configuration_generated", "containers_started", "routing_configured", "health_verified", "awaiting_installation"}

func (s *Server) manualDeploymentConfiguration(slug, target, appImage, webImage, domain string) map[string]any {
	return map[string]any{
		"deployment_slug": slug, "tenant_identifier": slug, "deployment_target": target, "domain": domain,
		"shared_runtime_identifier": s.sharedRuntimeID, "shared_runtime_compose": s.sharedRuntimeCompose,
		"shared_app_container": s.sharedAppContainer, "shared_web_container": s.sharedWebContainer,
		"gateway_container":        s.sharedGateway,
		"release_version":          s.sharedRuntimeVersion,
		"release_commit":           s.sharedRuntimeCommit,
		"shared_runtime_app_image": s.sharedRuntimeAppImage, "shared_runtime_web_image": s.sharedRuntimeWebImage,
		"app_image": appImage, "web_image": webImage,
		"runtime":  "Shared Laravel, web and Nginx services; verify tenant support in the deployed release",
		"database": "Separate database and restricted account per school; manual provisioning",
		"redis":    "Shared Redis with school-specific ACL/key and queue isolation; verify in the app",
		"storage":  "Shared runtime with school-specific storage scope; verify in the app",
	}
}

func (s *Server) alignProvisioningToSharedRuntime(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if requestID == "" {
		fail(w, http.StatusBadRequest, "provisioning request id is required")
		return
	}
	if !approvedImageDigest(s.sharedRuntimeAppImage) || !approvedImageDigest(s.sharedRuntimeWebImage) {
		fail(w, http.StatusServiceUnavailable, "configured shared runtime image references are not valid immutable digests")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "deployment release could not be updated")
		return
	}
	defer tx.Rollback(r.Context())
	var status, oldAppImage, oldWebImage string
	if err = tx.QueryRow(r.Context(), `SELECT status,app_image,web_image FROM provisioning_requests WHERE id=$1 FOR UPDATE`, requestID).Scan(&status, &oldAppImage, &oldWebImage); err != nil {
		fail(w, http.StatusNotFound, "provisioning request not found")
		return
	}
	if !manualRuntimeAlignmentAllowed(status) {
		fail(w, http.StatusConflict, "shared runtime images can only be aligned before installation starts")
		return
	}
	if oldAppImage == s.sharedRuntimeAppImage && oldWebImage == s.sharedRuntimeWebImage {
		reply(w, http.StatusOK, map[string]any{"id": requestID, "status": status, "app_image": oldAppImage, "web_image": oldWebImage, "already_aligned": true})
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE provisioning_manual_checks SET status='pending',notes='',verified_by=NULL,verified_at=NULL,updated_at=NOW() WHERE provisioning_id=$1`, requestID); err != nil {
		fail(w, http.StatusInternalServerError, manualCheckDatabaseFailure("release checklist reset", err))
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE provisioning_requests SET app_image=$1,web_image=$2,status='pending_approval',approved_by=NULL,failure_message='',updated_at=NOW() WHERE id=$3`, s.sharedRuntimeAppImage, s.sharedRuntimeWebImage, requestID); err != nil {
		fail(w, http.StatusInternalServerError, "deployment release could not be updated")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		fail(w, http.StatusInternalServerError, "deployment release could not be updated")
		return
	}
	details, _ := json.Marshal(map[string]string{"previous_app_image": oldAppImage, "previous_web_image": oldWebImage, "shared_runtime_app_image": s.sharedRuntimeAppImage, "shared_runtime_web_image": s.sharedRuntimeWebImage})
	_, _ = s.db.Exec(r.Context(), `INSERT INTO audit_events(id,actor_id,action,entity_type,entity_id,details) VALUES($1,$2,'provisioning.shared_runtime_aligned','provisioning_request',$3,$4::jsonb)`, id(), actor(r).ID, requestID, string(details))
	reply(w, http.StatusOK, map[string]any{"id": requestID, "status": "pending_approval", "app_image": s.sharedRuntimeAppImage, "web_image": s.sharedRuntimeWebImage, "approval_cleared": true})
}

func pageSize(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n <= 0 {
		n = 25
	}
	if n > 100 {
		n = 100
	}
	return n
}

func pageOffset(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if n < 0 {
		return 0
	}
	return n
}

func (s *Server) provisioningDetail(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if requestID == "" {
		fail(w, http.StatusBadRequest, "provisioning request id is required")
		return
	}
	var item = map[string]any{}
	var created, updated time.Time
	var schoolID, name, code, email, phone, address, website, domain, hosting, slug, target, appImage, webImage, status, correlation, failure, requestedBy, approvedBy string
	var attempts int
	err := s.db.QueryRow(r.Context(), `SELECT pr.id::text,pr.school_id::text,sc.name,sc.code,sc.contact_email,sc.contact_phone,sc.address,sc.website,sc.domain,sc.hosting,pr.deployment_slug,pr.deployment_target,pr.app_image,pr.web_image,pr.status,pr.correlation_id,pr.failure_message,pr.attempt_count,pr.created_at,pr.updated_at,COALESCE(requester.name,''),COALESCE(approver.name,'') FROM provisioning_requests pr JOIN schools sc ON sc.id=pr.school_id LEFT JOIN operators requester ON requester.id=pr.requested_by LEFT JOIN operators approver ON approver.id=pr.approved_by WHERE pr.id=$1`, requestID).Scan(&requestID, &schoolID, &name, &code, &email, &phone, &address, &website, &domain, &hosting, &slug, &target, &appImage, &webImage, &status, &correlation, &failure, &attempts, &created, &updated, &requestedBy, &approvedBy)
	if err != nil {
		fail(w, http.StatusNotFound, "provisioning request not found")
		return
	}
	item["id"], item["school_id"], item["school_name"], item["school_code"] = requestID, schoolID, name, code
	item["school_contact_email"], item["school_contact_phone"], item["school_address"], item["school_website"] = email, phone, address, website
	item["domain"], item["hosting"], item["deployment_slug"], item["deployment_target"] = domain, hosting, slug, target
	item["app_image"], item["web_image"], item["status"], item["correlation_id"] = appImage, webImage, status, correlation
	item["failure_message"], item["attempt_count"], item["created_at"], item["updated_at"] = failure, attempts, created, updated
	item["requested_by_name"], item["approved_by_name"] = requestedBy, approvedBy
	item["configuration"] = s.manualDeploymentConfiguration(slug, target, appImage, webImage, domain)
	rows, err := s.db.Query(r.Context(), `SELECT step,status,message,started_at,completed_at FROM provisioning_steps WHERE provisioning_id=$1 ORDER BY started_at,step`, requestID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "provisioning steps unavailable")
		return
	}
	defer rows.Close()
	byStep := map[string]map[string]any{}
	for rows.Next() {
		var step, stepStatus, message string
		var started time.Time
		var completed *time.Time
		if err := rows.Scan(&step, &stepStatus, &message, &started, &completed); err != nil {
			fail(w, 500, "provisioning steps unavailable")
			return
		}
		byStep[step] = map[string]any{"step": step, "status": stepStatus, "message": message, "started_at": started, "completed_at": completed}
	}
	steps := make([]map[string]any, 0, len(deploymentStepOrder))
	completed := 0
	for _, step := range deploymentStepOrder {
		if value, ok := byStep[step]; ok {
			steps = append(steps, value)
			if value["status"] == "succeeded" {
				completed++
			}
		} else {
			steps = append(steps, map[string]any{"step": step, "status": "pending", "message": "Waiting for provisioner", "completed_at": nil})
		}
	}
	item["steps"] = steps
	item["progress"] = map[string]any{"completed": completed, "total": len(deploymentStepOrder), "percent": completed * 100 / len(deploymentStepOrder)}
	reply(w, 200, item)
}

func (s *Server) provisioningAudit(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if requestID == "" {
		fail(w, 400, "provisioning request id is required")
		return
	}
	var schoolID string
	if err := s.db.QueryRow(r.Context(), `SELECT school_id::text FROM provisioning_requests WHERE id=$1`, requestID).Scan(&schoolID); err != nil {
		fail(w, 404, "provisioning request not found")
		return
	}
	// Older registration events used the school ID as their audit entity.
	const matchingEvents = `a.entity_type='provisioning_request' AND (a.entity_id=$1 OR (a.entity_id=$2 AND a.action='provisioning.request.created'))`
	limit, offset := pageSize(r), pageOffset(r)
	var total int
	if err := s.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM audit_events a WHERE `+matchingEvents, requestID, schoolID).Scan(&total); err != nil {
		fail(w, 500, "audit unavailable")
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT a.id::text,a.action,a.entity_type,a.entity_id,a.details,a.created_at,COALESCE(o.name,''),COALESCE(o.email,'') FROM audit_events a LEFT JOIN operators o ON o.id=a.actor_id WHERE `+matchingEvents+` ORDER BY a.created_at DESC,a.id DESC LIMIT $3 OFFSET $4`, requestID, schoolID, limit, offset)
	if err != nil {
		fail(w, 500, "audit unavailable")
		return
	}
	defer rows.Close()
	events := make([]map[string]any, 0)
	for rows.Next() {
		var idv, action, typ, entity, actorName, actorEmail string
		var details any
		var at time.Time
		if err := rows.Scan(&idv, &action, &typ, &entity, &details, &at, &actorName, &actorEmail); err != nil {
			fail(w, 500, "audit unavailable")
			return
		}
		events = append(events, map[string]any{"id": idv, "action": action, "entity_type": typ, "entity_id": entity, "details": details, "created_at": at, "actor_name": actorName, "actor_email": actorEmail})
	}
	reply(w, 200, map[string]any{"items": events, "pagination": map[string]any{"limit": limit, "offset": offset, "total": total, "has_more": offset+len(events) < total}})
}

func (s *Server) provisioningConfiguration(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if requestID == "" {
		fail(w, 400, "provisioning request id is required")
		return
	}
	var slug, target, appImage, webImage, domain, status string
	if err := s.db.QueryRow(r.Context(), `SELECT pr.deployment_slug,pr.deployment_target,pr.app_image,pr.web_image,sc.domain,pr.status FROM provisioning_requests pr JOIN schools sc ON sc.id=pr.school_id WHERE pr.id=$1`, requestID).Scan(&slug, &target, &appImage, &webImage, &domain, &status); err != nil {
		fail(w, 404, "provisioning request not found")
		return
	}
	blockers := deploymentBlockers()
	reply(w, 200, map[string]any{"id": requestID, "status": status, "configuration": s.manualDeploymentConfiguration(slug, target, appImage, webImage, domain), "review": map[string]any{"eligible": len(blockers) == 0, "blockers": blockers, "immutable": true}})
}

func (s *Server) manualCompleteProvisioning(w http.ResponseWriter, r *http.Request) {
	var request struct {
		URLCheckPassed bool `json:"url_check_passed"`
	}
	if body(r, &request) != nil || !request.URLCheckPassed {
		fail(w, http.StatusBadRequest, "successful school URL check is required")
		return
	}
	requestID := strings.TrimSpace(r.PathValue("id"))
	if requestID == "" {
		fail(w, http.StatusBadRequest, "provisioning request id is required")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "manual deployment status could not be saved")
		return
	}
	defer tx.Rollback(r.Context())
	var status, approvedBy, domain string
	if err = tx.QueryRow(r.Context(), `SELECT pr.status,COALESCE(pr.approved_by::text,''),sc.domain FROM provisioning_requests pr JOIN schools sc ON sc.id=pr.school_id WHERE pr.id=$1 FOR UPDATE OF pr`, requestID).Scan(&status, &approvedBy, &domain); err != nil {
		fail(w, http.StatusNotFound, "provisioning request not found")
		return
	}
	if !validManualDeploymentDomain(domain) {
		fail(w, http.StatusConflict, "deployment domain must be a hostname without credentials, paths, query strings, fragments or ports")
		return
	}
	if !manualChecklistEditable(status, approvedBy != "") {
		fail(w, http.StatusConflict, "deployment approval is required before completion")
		return
	}
	var completed int
	if err = tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM provisioning_manual_checks WHERE provisioning_id=$1 AND status='completed'`, requestID).Scan(&completed); err != nil {
		fail(w, http.StatusInternalServerError, "manual verification status is unavailable")
		return
	}
	if !manualCompletionAllowed(status, approvedBy != "", completed, len(manualDeploymentCheckOrder)) {
		fail(w, http.StatusConflict, "complete every mandatory manual verification step before marking the deployment successful")
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE provisioning_requests SET status='manual_deployment',failure_message='',updated_at=NOW() WHERE id=$1`, requestID); err != nil {
		fail(w, http.StatusInternalServerError, "manual deployment status could not be saved")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		fail(w, http.StatusInternalServerError, "manual deployment status could not be saved")
		return
	}
	s.audit(r.Context(), actor(r), "provisioning.manual.completed", "provisioning_request", requestID)
	reply(w, http.StatusOK, map[string]any{"id": requestID, "status": "manual_deployment"})
}
