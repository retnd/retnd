//go:build unix

package safefile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const maxLinkHops = 40

func WriteOwnLinked(path string, data []byte, perm os.FileMode) error {
	err := writeOwnLinked(path, data, perm)
	var pathErr *os.PathError
	if err == nil || errors.Is(err, ErrSymlink) || errors.As(err, &pathErr) {
		return err
	}
	return &os.PathError{Op: "write", Path: path, Err: err}
}

func writeOwnLinked(path string, data []byte, perm os.FileMode) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	dirFD, name, viaLink, err := walkTrustedLinks(abs)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(dirFD) }()
	var dir unix.Stat_t
	if err := unix.Fstat(dirFD, &dir); err != nil {
		return err
	}
	strict := os.Geteuid() == 0
	if viaLink && strict && !onlyRootWrites(dir) {
		return fmt.Errorf("%w: %s is a link to a file in a folder that another user can write to; retnd running as root does not write there, so move the file to a folder only root can write to, or replace the link with the file", ErrSymlink, path)
	}
	var existing unix.Stat_t
	statErr := unix.Fstatat(dirFD, name, &existing, unix.AT_SYMLINK_NOFOLLOW)
	if statErr != nil && !errors.Is(statErr, unix.ENOENT) {
		return statErr
	}
	exists := statErr == nil
	if viaLink && strict && exists && (existing.Mode&unix.S_IFMT != unix.S_IFREG || existing.Uid != 0) {
		return fmt.Errorf("%w: %s is a link to something that is not a regular file owned by root; retnd running as root does not write there, so replace the link with the file", ErrSymlink, path)
	}
	sweepBeside(dirFD, name)
	err = replaceBeside(dirFD, name, data, perm)
	if err != nil && exists && (errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM)) {
		err = rewriteInPlace(dirFD, name, data)
	}
	if err != nil {
		return err
	}
	return syncFolder(dirFD)
}

func onlyRootWrites(st unix.Stat_t) bool {
	return st.Uid == 0 && st.Mode&0o022 == 0
}

func syncFolder(dirFD int) error {
	fd, err := unix.Openat(dirFD, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.EACCES) {
			return nil
		}
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	return unix.Fsync(fd)
}

func walkTrustedLinks(abs string) (int, string, bool, error) {
	cur, err := unix.Open("/", folderFlags, 0)
	if err != nil {
		return -1, "", false, err
	}
	pending := pathParts(abs)
	hops := 0
	viaLink := false
	strict := os.Geteuid() == 0
	fail := func(err error) (int, string, bool, error) {
		_ = unix.Close(cur)
		return -1, "", false, err
	}
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		last := len(pending) == 0
		if part == ".." {
			up, err := unix.Openat(cur, "..", folderFlags, 0)
			if err != nil {
				return fail(err)
			}
			_ = unix.Close(cur)
			cur = up
			continue
		}
		var st unix.Stat_t
		if err := unix.Fstatat(cur, part, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if errors.Is(err, unix.ENOENT) && last {
				return cur, part, viaLink, nil
			}
			return fail(err)
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK {
			hops++
			if last {
				viaLink = true
			}
			if hops > maxLinkHops {
				return fail(fmt.Errorf("%w: %s goes through more than %d links", ErrSymlink, abs, maxLinkHops))
			}
			dest, linkStat, err := readLinkOf(cur, part)
			if err != nil {
				return fail(err)
			}
			var holder unix.Stat_t
			if err := unix.Fstat(cur, &holder); err != nil {
				return fail(err)
			}
			if strict {
				if !onlyRootWrites(holder) {
					return fail(fmt.Errorf("%w: %s goes through a link in a folder that another user can change; retnd running as root follows a link only in a folder that only root can write to, so move the link there or replace it with the file", ErrSymlink, abs))
				}
				if linkStat.Uid != 0 {
					return fail(fmt.Errorf("%w: %s goes through a link owned by user %d; retnd running as root follows only links root owns, so remove the link or replace it with the file", ErrSymlink, abs, linkStat.Uid))
				}
			} else if last && holder.Mode&unix.S_ISVTX != 0 && holder.Mode&0o002 != 0 && linkStat.Uid != uint32(os.Geteuid()) && linkStat.Uid != holder.Uid {
				return fail(fmt.Errorf("%w: %s goes through a link owned by user %d in a shared folder (sticky and writable by everyone) that neither you nor the folder's owner made; retnd follows such a link only if you or the folder's owner created it, so remove the link or replace it with the file", ErrSymlink, abs, linkStat.Uid))
			}
			if strings.HasPrefix(dest, "/") {
				root, err := unix.Open("/", folderFlags, 0)
				if err != nil {
					return fail(err)
				}
				_ = unix.Close(cur)
				cur = root
			}
			pending = append(pathParts(dest), pending...)
			continue
		}
		if last {
			return cur, part, viaLink, nil
		}
		next, err := unix.Openat(cur, part, folderFlags, 0)
		if err != nil {
			return fail(err)
		}
		_ = unix.Close(cur)
		cur = next
	}
	return fail(fmt.Errorf("%s does not name a file", abs))
}

func pathParts(p string) []string {
	var parts []string
	for _, part := range strings.Split(p, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	return parts
}

func replaceBeside(dirFD int, name string, data []byte, perm os.FileMode) error {
	var fd int
	var tmp string
	var err error
	for i := 0; i < 100; i++ {
		n, randErr := rand.Int(rand.Reader, big.NewInt(1_000_000_000))
		if randErr != nil {
			return randErr
		}
		tmp = tempName(name, n.Int64())
		fd, err = unix.Openat(dirFD, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm))
		if !errors.Is(err, unix.EEXIST) {
			break
		}
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	fail := func(err error) error {
		_ = f.Close()
		_ = unix.Unlinkat(dirFD, tmp, 0)
		return err
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = unix.Unlinkat(dirFD, tmp, 0)
		return err
	}
	if err := unix.Renameat(dirFD, tmp, dirFD, name); err != nil {
		_ = unix.Unlinkat(dirFD, tmp, 0)
		return err
	}
	return nil
}

func rewriteInPlace(dirFD int, name string, data []byte) error {
	fd, err := unix.Openat(dirFD, name, unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("%w: %s is not a regular file", ErrSymlink, name)
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func sweepBeside(dirFD int, base string) {
	fd, err := unix.Openat(dirFD, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	d := os.NewFile(uintptr(fd), ".")
	defer func() { _ = d.Close() }()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return
	}
	for _, n := range names {
		if !isOurTempName(n, base) {
			continue
		}
		fd, err := unix.Openat(dirFD, n, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		f := os.NewFile(uintptr(fd), n)
		info, err := f.Stat()
		_ = f.Close()
		if err == nil && info.Mode().IsRegular() && ownedByUs(info) && time.Since(info.ModTime()) > staleTempAge {
			_ = unix.Unlinkat(dirFD, n, 0)
		}
	}
}
