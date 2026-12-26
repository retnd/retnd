//go:build linux

package safefile

import "golang.org/x/sys/unix"

func readLinkOf(folder int, name string) (string, unix.Stat_t, error) {
	var st unix.Stat_t
	fd, err := unix.Openat(folder, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", st, err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Fstat(fd, &st); err != nil {
		return "", st, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFLNK {
		return "", st, unix.ELOOP
	}
	buf := make([]byte, 4096)
	n, err := unix.Readlinkat(fd, "", buf)
	if err != nil {
		return "", st, err
	}
	return string(buf[:n]), st, nil
}
