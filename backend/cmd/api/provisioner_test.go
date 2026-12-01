package main

import (
	"net/url"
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
