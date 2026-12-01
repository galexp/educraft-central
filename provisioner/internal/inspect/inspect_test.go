package inspect

import (
	"context"
	"strings"
	"testing"
)

type fakeRunner struct{}

func (fakeRunner) Run(context.Context, string, ...string) ([]byte, error) {
	return nil, context.DeadlineExceeded
}
func TestInspectionDoesNotRequireDocker(t *testing.T) {
	r := Run(context.Background(), "inspect", Options{Runner: fakeRunner{}})
	if !r.Ready {
		t.Fatal("inspection should produce a report even when prerequisites are missing")
	}
	for _, item := range r.Results {
		if strings.Contains(strings.ToLower(item.Detail), "secret") && strings.Contains(strings.ToLower(item.Detail), "value") {
			t.Fatal("report leaked secret detail")
		}
	}
}
func TestDoctorFailsMissingPrerequisites(t *testing.T) {
	r := Run(context.Background(), "doctor", Options{Runner: fakeRunner{}})
	if r.Ready {
		t.Fatal("doctor accepted missing prerequisites")
	}
}
