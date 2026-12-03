//go:build linux

package dockerhelper

import "testing"

func TestProcIDsRejectsIncompleteStatus(t *testing.T) {
	if _, _, err := procIDs("Name:\tdockerd\nUid:\t1001\t1001\t1001\t1001\n"); err == nil {
		t.Fatal("missing GID accepted")
	}
	uid, gid, err := procIDs("Name:\tdockerd\nUid:\t1001\t1001\t1001\t1001\nGid:\t1002\t1002\t1002\t1002\n")
	if err != nil || uid != 1001 || gid != 1002 {
		t.Fatalf("unexpected process credentials: %d %d %v", uid, gid, err)
	}
}
