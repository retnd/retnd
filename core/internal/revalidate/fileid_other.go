//go:build !unix

package revalidate

import "io/fs"

func fileIDOf(info fs.FileInfo) FileID {
	return FileID{Size: info.Size(), MtimeNS: info.ModTime().UnixNano()}
}
