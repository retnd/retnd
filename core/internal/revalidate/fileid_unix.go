//go:build unix

package revalidate

import (
	"io/fs"
	"syscall"
)

func fileIDOf(info fs.FileInfo) FileID {
	id := FileID{Size: info.Size(), MtimeNS: info.ModTime().UnixNano()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		id.Dev = uint64(st.Dev)
		id.Inode = uint64(st.Ino)
	}
	return id
}
