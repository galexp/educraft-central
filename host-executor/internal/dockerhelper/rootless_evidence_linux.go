//go:build linux

package dockerhelper

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func verifyMarkerOwnership(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("disposable marker stat failed: %w", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || st.Gid != 0 {
		return fmt.Errorf("disposable marker must be root-owned")
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("disposable marker parent unavailable: %w", err)
	}
	pst, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || pst.Uid != 0 || pst.Gid != 0 || parent.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("disposable marker parent is unsafe")
	}
	return nil
}

func observeRootlessProcess(ctx context.Context, c RootlessEvidenceConfig) (RootlessEnvironmentObservation, error) {
	pidBytes, err := os.ReadFile(c.DaemonPIDFile)
	if err != nil {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon PID file unavailable: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil || pid <= 1 {
		return RootlessEnvironmentObservation{}, fmt.Errorf("invalid daemon PID")
	}
	pidInfo, err := os.Lstat(c.DaemonPIDFile)
	if err != nil || pidInfo.Mode()&os.ModeSymlink != 0 || !pidInfo.Mode().IsRegular() || pidInfo.Mode().Perm()&0007 != 0 {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon PID file is unsafe")
	}
	pidStat, ok := pidInfo.Sys().(*syscall.Stat_t)
	if !ok || pidStat.Uid != c.Spec.ServiceUID || pidStat.Gid != c.Spec.ServiceGID {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon PID file ownership is unsafe")
	}
	status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon process unavailable: %w", err)
	}
	uid, gid, err := procIDs(string(status))
	if err != nil || uid != c.Spec.ServiceUID || gid != c.Spec.ServiceGID || uid == 0 {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon process UID/GID is unsafe")
	}
	startTime, err := procStartTime(pid)
	if err != nil {
		return RootlessEnvironmentObservation{}, err
	}
	cmdline, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	cmd := strings.ReplaceAll(string(cmdline), "\x00", " ")
	if err != nil || !strings.Contains(cmd, c.ExpectedDaemonCommand) || !strings.Contains(cmd, c.Spec.DataRoot) || !strings.Contains(cmd, c.Spec.SocketPath) {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon command identity mismatch")
	}
	netNS, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "ns/net"))
	if err != nil {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon network namespace unavailable: %w", err)
	}
	mntNS, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "ns/mnt"))
	if err != nil {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon mount namespace unavailable: %w", err)
	}
	selfNet, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		return RootlessEnvironmentObservation{}, fmt.Errorf("verifier network namespace unavailable: %w", err)
	}
	selfMnt, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		return RootlessEnvironmentObservation{}, fmt.Errorf("verifier mount namespace unavailable: %w", err)
	}
	if c.RequireNamespaceSeparation && (netNS == selfNet || mntNS == selfMnt) {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon namespace is not separate from verifier")
	}
	obs, err := ObserveRootlessPaths(c.Spec)
	if err != nil {
		return RootlessEnvironmentObservation{}, err
	}
	obs.RootlessServiceUID = uid
	identity, err := VerifyReadOnlyDaemonIdentity(ctx, ReadOnlyDockerConfig{SocketPath: c.Spec.SocketPath, ExpectedDaemonID: c.Spec.ExpectedDaemonID})
	if err != nil {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon identity probe failed: %w", err)
	}
	obs.Daemon = identity
	endTime, err := procStartTime(pid)
	if err != nil || endTime != startTime {
		return RootlessEnvironmentObservation{}, fmt.Errorf("daemon PID was reused during observation")
	}
	obs.FilesystemNamespaceIsolated = mntNS != selfMnt
	obs.NetworkNamespaceIsolated = netNS != selfNet
	obs.PrivilegedAccess = uid == 0
	return obs, nil
}

func procStartTime(pid int) (string, error) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", fmt.Errorf("daemon process start time unavailable: %w", err)
	}
	close := strings.LastIndex(string(b), ") ")
	if close < 0 {
		return "", fmt.Errorf("invalid daemon process stat")
	}
	fields := strings.Fields(string(b)[close+2:])
	if len(fields) <= 19 {
		return "", fmt.Errorf("daemon process start time unavailable")
	}
	return fields[19], nil
}

func procIDs(status string) (uint32, uint32, error) {
	var uid, gid uint32
	var haveUID, haveGID bool
	for _, line := range strings.Split(status, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "Uid:":
			n, err := strconv.ParseUint(fields[1], 10, 32)
			if err != nil {
				return 0, 0, err
			}
			uid, haveUID = uint32(n), true
		case "Gid:":
			n, err := strconv.ParseUint(fields[1], 10, 32)
			if err != nil {
				return 0, 0, err
			}
			gid, haveGID = uint32(n), true
		}
	}
	if !haveUID || !haveGID {
		return 0, 0, fmt.Errorf("process credentials unavailable")
	}
	return uid, gid, nil
}
