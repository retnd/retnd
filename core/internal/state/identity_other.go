//go:build !linux && !darwin && !freebsd && !netbsd

package state

import "io/fs"

func statExtras(fs.FileInfo) (dev, inode uint64, ctimeNS int64) {
	return 0, 0, 0
}
