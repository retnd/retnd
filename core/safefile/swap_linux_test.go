//go:build linux

package safefile

import "golang.org/x/sys/unix"

func swapLoop(path, spare string) {
	for {
		_ = unix.Renameat2(unix.AT_FDCWD, path, unix.AT_FDCWD, spare, unix.RENAME_EXCHANGE)
	}
}
