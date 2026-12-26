//go:build darwin

package safefile

import "golang.org/x/sys/unix"

const folderFlags = unix.O_SEARCH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
