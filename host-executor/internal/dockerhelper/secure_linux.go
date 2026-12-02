//go:build linux

package dockerhelper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const maxStateBytes = 4 << 20

// openDirChain walks every component from the root descriptor. O_NOFOLLOW is
// applied at each openat boundary, so a replaced ancestor cannot redirect a
// security-sensitive operation through a symlink.
func openDirChain(path string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("absolute path required")
	}
	fd, err := unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	closeFD := true
	defer func() {
		if closeFD {
			_ = unix.Close(fd)
		}
	}()
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Clean(path), string(filepath.Separator)), string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return nil, fmt.Errorf("parent traversal is forbidden")
		}
		next, e := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if e != nil {
			return nil, e
		}
		_ = unix.Close(fd)
		fd = next
	}
	closeFD = false
	return os.NewFile(uintptr(fd), path), nil
}

func secureParent(path string) error {
	d := filepath.Dir(path)
	f, err := ensureDirChain(d)
	if err != nil {
		return fmt.Errorf("secure parent: %w", err)
	}
	defer f.Close()
	return validateDirFD(f, true)
}

func ensureLockDir(path string) error {
	f, err := ensureDirChain(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return validateDirFD(f, true)
}

func ensureDirChain(path string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("absolute path required")
	}
	fd, err := unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	closeFD := true
	defer func() {
		if closeFD {
			_ = unix.Close(fd)
		}
	}()
	clean := strings.TrimPrefix(filepath.Clean(path), string(filepath.Separator))
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return nil, fmt.Errorf("parent traversal is forbidden")
		}
		next, e := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if e != nil {
			if !errors.Is(e, unix.ENOENT) {
				return nil, e
			}
			if e = unix.Mkdirat(fd, part, 0750); e != nil && !errors.Is(e, unix.EEXIST) {
				return nil, e
			}
			next, e = unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
			if e != nil {
				return nil, e
			}
		}
		_ = unix.Close(fd)
		fd = next
	}
	closeFD = false
	return os.NewFile(uintptr(fd), path), nil
}

func validateDirFD(f *os.File, owner bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0022 != 0 {
		return fmt.Errorf("directory descriptor is unsafe")
	}
	if owner && st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("directory ownership is unsafe")
	}
	return nil
}
func validateRegularFD(f *os.File, writable bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("file descriptor is unsafe")
	}
	if st.Mode&0077 != 0 {
		return fmt.Errorf("file permissions are unsafe")
	}
	if writable && st.Mode&0200 == 0 {
		return fmt.Errorf("file is not writable")
	}
	return nil
}

func openOwnedLock(path string) (*os.File, error) {
	dir, err := openDirChain(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err = validateDirFD(dir, true); err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err = validateRegularFD(f, true); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func readStateFile(path string) ([]byte, error) {
	dir, err := openDirChain(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err = validateDirFD(dir, true); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(dir.Fd()), filepath.Base(path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	if err = validateRegularFD(f, false); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxStateBytes {
		return nil, fmt.Errorf("state file is too large")
	}
	return b, nil
}

func writeStateFile(path string, data []byte) error {
	dir, err := openDirChain(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = validateDirFD(dir, true); err != nil {
		return err
	}
	var tmp *os.File
	var name string
	for i := 0; i < 16; i++ {
		name = fmt.Sprintf(".docker-state-%d-%d", os.Getpid(), i)
		fd, e := unix.Openat(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
		if e == nil {
			tmp = os.NewFile(uintptr(fd), name)
			break
		}
	}
	if tmp == nil {
		return fmt.Errorf("cannot create state staging file")
	}
	remove := true
	defer func() {
		if remove {
			_ = unix.Unlinkat(int(dir.Fd()), name, 0)
		}
		_ = tmp.Close()
	}()
	if err = validateRegularFD(tmp, true); err != nil {
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = unix.Renameat(int(dir.Fd()), name, int(dir.Fd()), filepath.Base(path)); err != nil {
		return err
	}
	remove = false
	return dir.Sync()
}

func openAuditFile(path string) (*os.File, error) {
	dir, err := openDirChain(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err = validateDirFD(dir, true); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(dir.Fd()), filepath.Base(path), unix.O_WRONLY|unix.O_APPEND|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err = validateRegularFD(f, true); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func validateAuditFile(f *os.File) error { return validateRegularFD(f, true) }
