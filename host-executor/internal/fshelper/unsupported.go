//go:build !linux

package fshelper

import "fmt"

func Prepare(string, string) (string, error) {
	return "", fmt.Errorf("filesystem helper requires Linux openat support")
}
func WriteManaged(string, string, string, string) (string, error) {
	return "", fmt.Errorf("filesystem helper requires Linux openat support")
}
func Rollback(string, string) error {
	return fmt.Errorf("filesystem helper requires Linux openat support")
}
