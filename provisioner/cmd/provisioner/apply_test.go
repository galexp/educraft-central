package main

import (
	"github.com/techknights/educraft360-central/provisioner/internal/config"
	"strings"
	"testing"
)

func TestApplyRejectsDisabled(t *testing.T) {
	_, err := buildApplyAdapters(config.Config{})
	if err == nil || !strings.Contains(err.Error(), "explicit enablement") {
		t.Fatalf("unexpected result: %v", err)
	}
}
func TestApplyRejectsMissingBoundaries(t *testing.T) {
	_, err := buildApplyAdapters(config.Config{ApplyEnabled: true, DryRun: false})
	if err == nil || !strings.Contains(err.Error(), "missing required apply configuration") {
		t.Fatalf("unexpected result: %v", err)
	}
}
