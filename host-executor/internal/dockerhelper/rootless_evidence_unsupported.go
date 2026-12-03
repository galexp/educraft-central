//go:build !linux

package dockerhelper

import (
	"context"
	"fmt"
)

func observeRootlessProcess(context.Context, RootlessEvidenceConfig) (RootlessEnvironmentObservation, error) {
	return RootlessEnvironmentObservation{}, fmt.Errorf("Level 2 evidence collection requires Linux")
}
