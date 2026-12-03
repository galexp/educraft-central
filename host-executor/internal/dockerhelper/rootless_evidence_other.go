//go:build !linux

package dockerhelper

import "fmt"

func verifyMarkerOwnership(string) error {
	return fmt.Errorf("marker ownership verification requires Linux")
}
