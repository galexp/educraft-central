package dockerhelper

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func validEvidenceConfig(t *testing.T) RootlessEvidenceConfig {
	t.Helper()
	s, _ := rootlessSpec(t)
	return RootlessEvidenceConfig{
		MarkerPath: filepath.Join(filepath.Dir(s.DataRoot), "marker"), MarkerValue: "educraft360-disposable-rootless-vm-v1",
		DaemonPIDFile: filepath.Join(filepath.Dir(s.DataRoot), "dockerd.pid"), ExpectedDaemonCommand: "dockerd-rootless",
		RequireNamespaceSeparation: true, Spec: s,
	}
}

func TestDecodeRootlessEvidenceConfigIsStrict(t *testing.T) {
	c := validEvidenceConfig(t)
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeRootlessEvidenceConfig(b); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeRootlessEvidenceConfig(append(b, []byte(`{"unexpected":true}`)...)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	if _, err := DecodeRootlessEvidenceConfig([]byte(strings.Replace(string(b), "marker_value", "unknown", 1))); err == nil {
		t.Fatal("unknown JSON field accepted")
	}
	if _, err := DecodeRootlessEvidenceConfig([]byte(`{"marker_path":"/tmp/x"}`)); err == nil {
		t.Fatal("incomplete evidence configuration accepted")
	}
}

func TestRootlessEvidenceRequiresDisposableMarkerAndCommand(t *testing.T) {
	c := validEvidenceConfig(t)
	c.MarkerValue = ""
	if err := c.Validate(); err == nil {
		t.Fatal("empty marker accepted")
	}
	c = validEvidenceConfig(t)
	c.ExpectedDaemonCommand = ""
	if err := c.Validate(); err == nil {
		t.Fatal("empty daemon command accepted")
	}
	c = validEvidenceConfig(t)
	c.ExpectedDaemonCommand = "sh"
	if err := c.Validate(); err == nil {
		t.Fatal("unrelated process command accepted")
	}
	c = validEvidenceConfig(t)
	c.RequireNamespaceSeparation = false
	if err := c.Validate(); err == nil {
		t.Fatal("optional namespace separation accepted")
	}
}

func TestRunRootlessEvidenceFailsClosedWithUnverifiedChecks(t *testing.T) {
	c := validEvidenceConfig(t)
	c.MarkerPath = "relative-marker"
	r := RunRootlessEvidence(nil, c)
	if r.Ready || len(r.Checks) < 8 {
		t.Fatalf("invalid evidence was not reported fail-closed: %+v", r)
	}
	foundFailed, foundUnverified := false, false
	for _, check := range r.Checks {
		if check.Name == "configuration" && check.Status == "failed" {
			foundFailed = true
		}
		if check.Status == "unverified" {
			foundUnverified = true
		}
	}
	if !foundFailed || !foundUnverified {
		t.Fatalf("incomplete machine-readable report: %+v", r)
	}
}
