//go:build linux

package fshelper

import (
	"crypto/rand"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
)

func Prepare(root, project string) (string, error) {
	if !validProject(project) {
		return "", fmt.Errorf("invalid project identity")
	}
	if err := ownedDir(root); err != nil {
		return "", err
	}
	fd, e := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return "", e
	}
	defer unix.Close(fd)
	var before unix.Stat_t
	created := unix.Fstatat(fd, project, &before, unix.AT_SYMLINK_NOFOLLOW) == unix.ENOENT
	school, e := mkdirOpen(fd, project)
	if e != nil {
		return "", e
	}
	defer unix.Close(school)
	for _, name := range []string{"storage", "bootstrap-cache"} {
		child, e := mkdirOpen(school, name)
		if e != nil {
			return "", e
		}
		_ = unix.Close(child)
	}
	if created {
		m, e := unix.Openat(school, ".fs-helper-created", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
		if e != nil {
			return "", e
		}
		_, e = unix.Write(m, []byte("stage2\n"))
		if e == nil {
			e = unix.Fsync(m)
		}
		_ = unix.Close(m)
		if e != nil {
			return "", e
		}
		if e = unix.Fsync(school); e != nil {
			return "", e
		}
	}
	return filepath.Join(root, project), syncFD(school)
}
func Rollback(root, project string) error {
	if !validProject(project) {
		return fmt.Errorf("invalid project identity")
	}
	if err := ownedDir(root); err != nil {
		return err
	}
	r, e := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return e
	}
	defer unix.Close(r)
	d, e := openExisting(r, project)
	if e != nil {
		return e
	}
	defer unix.Close(d)
	if e = rejectTarget(d, ".fs-helper-created"); e != nil {
		return fmt.Errorf("rollback ownership marker missing")
	}
	for _, n := range []string{"bootstrap-cache", "storage"} {
		if e = unix.Unlinkat(d, n, unix.AT_REMOVEDIR); e != nil {
			return fmt.Errorf("rollback requires empty %s: %w", n, e)
		}
	}
	// Remove the ownership marker only after every approved child was
	// successfully removed. A failed rollback therefore remains retryable.
	if e = unix.Unlinkat(d, ".fs-helper-created", 0); e != nil {
		return e
	}
	if e = unix.Unlinkat(r, project, unix.AT_REMOVEDIR); e != nil {
		return fmt.Errorf("rollback requires empty school directory: %w", e)
	}
	return unix.Fsync(r)
}
func WriteManaged(root, project, name, content string) (string, error) {
	if !validProject(project) {
		return "", fmt.Errorf("invalid project identity")
	}
	if name != ".env" && name != "compose.yml" {
		return "", fmt.Errorf("managed file is not approved")
	}
	if len(content) > 1<<20 {
		return "", fmt.Errorf("managed file is too large")
	}
	if err := ownedDir(root); err != nil {
		return "", err
	}
	r, e := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return "", e
	}
	defer unix.Close(r)
	d, e := openExisting(r, project)
	if e != nil {
		return "", e
	}
	defer unix.Close(d)
	if err := rejectTarget(d, name); err != nil {
		return "", err
	}
	var random [8]byte
	if _, e = rand.Read(random[:]); e != nil {
		return "", e
	}
	tmp := fmt.Sprintf(".helper-%x", random)
	fd, e := unix.Openat(d, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return "", e
	}
	ok := false
	defer func() {
		if !ok {
			_ = unix.Unlinkat(d, tmp, 0)
		}
	}()
	if _, e = unix.Write(fd, []byte(content)); e == nil {
		e = unix.Fsync(fd)
	}
	_ = unix.Fchmod(fd, 0600)
	_ = unix.Close(fd)
	if e != nil {
		return "", e
	}
	if e = unix.Renameat(d, tmp, d, name); e != nil {
		return "", e
	}
	if e = unix.Fsync(d); e != nil {
		return "", e
	}
	ok = true
	return filepath.Join(root, project, name), nil
}
func mkdirOpen(parent int, name string) (int, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return -1, fmt.Errorf("unsafe path component")
	}
	if e := unix.Mkdirat(parent, name, 0750); e != nil && e != unix.EEXIST {
		return -1, e
	}
	fd, e := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e == nil {
		e = verifyDirFD(fd)
	}
	if e != nil && fd >= 0 {
		_ = unix.Close(fd)
	}
	return fd, e
}
func openExisting(parent int, name string) (int, error) { return mkdirOpenExisting(parent, name) }
func mkdirOpenExisting(parent int, name string) (int, error) {
	if name == "" || strings.ContainsAny(name, "/\\") {
		return -1, fmt.Errorf("unsafe path component")
	}
	fd, e := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e == nil {
		e = verifyDirFD(fd)
	}
	if e != nil && fd >= 0 {
		_ = unix.Close(fd)
	}
	return fd, e
}
func verifyDirFD(fd int) error {
	var st unix.Stat_t
	if e := unix.Fstat(fd, &st); e != nil {
		return e
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return fmt.Errorf("target is not a directory")
	}
	if st.Mode&0022 != 0 {
		return fmt.Errorf("directory is group/world-writable")
	}
	if uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("directory ownership is unsafe")
	}
	return nil
}

func validProject(project string) bool {
	if !strings.HasPrefix(project, ProjectPrefix) || len(project) == len(ProjectPrefix) {
		return false
	}
	return safe(project) && !strings.Contains(project, "/")
}
func rejectTarget(dir int, name string) error {
	var st unix.Stat_t
	if e := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); e != nil {
		if e == unix.ENOENT {
			return nil
		}
		return e
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return fmt.Errorf("managed file is symlink")
	}
	if st.Nlink > 1 {
		return fmt.Errorf("managed file has hard links")
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("managed target is not regular")
	}
	if st.Mode&0077 != 0 {
		return fmt.Errorf("managed target permissions are unsafe")
	}
	if uint64(st.Uid) != uint64(os.Geteuid()) {
		return fmt.Errorf("managed target ownership is unsafe")
	}
	return nil
}
func syncFD(fd int) error {
	if e := unix.Fsync(fd); e != nil {
		return e
	}
	return nil
}
