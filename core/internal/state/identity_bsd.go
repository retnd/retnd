//go:build darwin || freebsd || netbsd

package state

import (
	"io/fs"
	"syscall"
)

func statExtras(info fs.FileInfo) (dev, inode uint64, ctimeNS int64) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0
	}
	return uint64(st.Dev), uint64(st.Ino), st.Ctimespec.Nano()
}
