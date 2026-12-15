package main

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestProvisionerSignatureDeterministic(t *testing.T) {
	body := []byte(`{"status":"failed"}`)
	one := provisionerSignature("test-secret", "POST", "/api/provisioner/jobs/1/fail", "", "1796030400", "nonce-1", body)
	two := provisionerSignature("test-secret", "POST", "/api/provisioner/jobs/1/fail", "", "1796030400", "nonce-1", body)
	if one == "" || one != two {
		t.Fatalf("signature is not deterministic")
	}
	if one == provisionerSignature("other-secret", "POST", "/api/provisioner/jobs/1/fail", "", "1796030400", "nonce-1", body) {
		t.Fatalf("different secrets produced the same signature")
	}
}

func TestProvisionerLifecycleTransitions(t *testing.T) {
	valid := [][2]string{{"queued", "provisioning"}, {"provisioning", "awaiting_installation"}, {"provisioning", "failed"}, {"provisioning", "suspended"}}
	for _, pair := range valid {
		if !allowedProvisioningTransition(pair[0], pair[1]) {
			t.Errorf("expected %s -> %s to be valid", pair[0], pair[1])
		}
	}
	invalid := [][2]string{{"failed", "active"}, {"queued", "active"}, {"awaiting_installation", "active"}, {"provisioning", "active"}}
	for _, pair := range invalid {
		if allowedProvisioningTransition(pair[0], pair[1]) {
			t.Errorf("expected %s -> %s to be invalid", pair[0], pair[1])
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	got, ok := normalizeDomain("HTTPS://School.Example.com/")
	if !ok || got != "https://school.example.com" {
		t.Fatalf("unexpected normalized domain: %q %v", got, ok)
	}
	if _, ok = normalizeDomain("https://user:pass@example.com"); ok {
		t.Fatal("userinfo must be rejected")
	}
	if _, ok = normalizeDomain("not a domain"); ok {
		t.Fatal("invalid domain accepted")
	}
	if _, err := url.Parse("https://school.example.com"); err != nil {
		t.Fatal(err)
	}
}

func TestManualDeploymentCheckPolicy(t *testing.T) {
	seenChecks := map[string]bool{}
	for _, step := range manualDeploymentCheckOrder {
		if seenChecks[step] {
			t.Fatalf("duplicate manual checklist step %q", step)
		}
		seenChecks[step] = true
		if !validManualDeploymentCheck(step) {
			t.Fatalf("manual checklist step %q is not accepted by the API", step)
		}
	}
	if !manualChecklistEditable("approved", true) || !manualChecklistEditable("failed", true) || !manualChecklistEditable("awaiting_installation", true) || !manualChecklistEditable("active", true) {
		t.Fatal("approved manual deployment should allow checklist updates")
	}
	for _, state := range []struct {
		status       string
		hasApproval  bool
		completed    int
		wantComplete bool
	}{{"pending_approval", false, len(manualDeploymentCheckOrder), false}, {"approved", false, len(manualDeploymentCheckOrder), false}, {"approved", true, len(manualDeploymentCheckOrder) - 1, false}, {"approved", true, len(manualDeploymentCheckOrder), true}, {"awaiting_installation", true, len(manualDeploymentCheckOrder), true}, {"active", true, len(manualDeploymentCheckOrder), true}, {"queued", true, len(manualDeploymentCheckOrder), false}} {
		if got := manualCompletionAllowed(state.status, state.hasApproval, state.completed, len(manualDeploymentCheckOrder)); got != state.wantComplete {
			t.Errorf("manualCompletionAllowed(%q, %v, %d)=%v, want %v", state.status, state.hasApproval, state.completed, got, state.wantComplete)
		}
	}
	if !manualCheckEvidenceRequired("tenant_mapping") || !manualCheckEvidenceRequired("database") || !manualCheckEvidenceRequired("storage") || !manualCheckEvidenceRequired("redis_queue") || !manualCheckEvidenceRequired("ai_credentials") {
		t.Fatal("tenant and data isolation checks must require operator evidence")
	}
	if manualCheckEvidenceRequired("dns") {
		t.Fatal("basic network checks should not require an operator note")
	}
	if status, _ := defaultManualCheck("tenant_mapping"); status != "blocked" {
		t.Fatalf("tenant mapping must begin blocked without release evidence, got %q", status)
	}
	if status, _ := defaultManualCheck("isolation"); status != "blocked" {
		t.Fatalf("cross-school isolation must begin blocked without evidence, got %q", status)
	}
	if got := manualCheckViewRoles(); strings.Join(got, ",") != "owner,admin,support" {
		t.Fatalf("unexpected checklist read permissions: %v", got)
	}
	if got := manualCheckEditRoles(); strings.Join(got, ",") != "owner,admin" {
		t.Fatalf("unexpected checklist write permissions: %v", got)
	}
	if !manualNotesContainSecret("database password=hunter2") || !manualNotesContainSecret("Authorization: Bearer abc123") {
		t.Fatal("secret-like operator notes should be rejected")
	}
	if manualNotesContainSecret("Verified via diagnostic run 2026-12-15; credentials were not displayed") {
		t.Fatal("sanitised verification notes should be accepted")
	}
	for _, domain := range []string{"https://demo.educraft360.com/", "demo.educraft360.com"} {
		if !validManualDeploymentDomain(domain) {
			t.Errorf("valid hostname %q was rejected", domain)
		}
	}
	for _, domain := range []string{"https://demo.educraft360.com/path", "https://user:pass@demo.educraft360.com", "https://demo.educraft360.com:8443", "https://demo.educraft360.com/?next=other", "https://127.0.0.1/"} {
		if validManualDeploymentDomain(domain) {
			t.Errorf("unsafe hostname input %q was accepted", domain)
		}
	}
}

func TestManualChecklistMigrationPersistsAuditFieldsAndStatuses(t *testing.T) {
	schema, err := os.ReadFile("../../migrations/003_manual_deployment_checks.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"provisioning_manual_checks", "provisioning_id", "verified_by", "verified_at", "'isolation'", "PRIMARY KEY(provisioning_id,step)", "'pending','completed','blocked'", "ON DELETE CASCADE"} {
		if !strings.Contains(string(schema), required) {
			t.Errorf("manual checklist migration is missing %q", required)
		}
	}
}
