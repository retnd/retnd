//go:build unix && !linux

package safefile

import "golang.org/x/sys/unix"

func readLinkOf(folder int, name string) (string, unix.Stat_t, error) {
	var before, after unix.Stat_t
	if err := unix.Fstatat(folder, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", before, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFLNK {
		return "", before, unix.ELOOP
	}
	buf := make([]byte, 4096)
	n, err := unix.Readlinkat(folder, name, buf)
	if err != nil {
		return "", before, err
	}
	if err := unix.Fstatat(folder, name, &after, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", before, err
	}
	if after.Dev != before.Dev || after.Ino != before.Ino || after.Uid != before.Uid {
		return "", before, unix.ELOOP
	}
	return string(buf[:n]), before, nil
}
