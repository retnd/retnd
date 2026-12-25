package state

import "io/fs"

type FileIdentity struct {
	Dev, Inode uint64
	Size       int64
	MtimeNS    int64
	CtimeNS    int64
}

func IdentityOf(info fs.FileInfo) FileIdentity {
	dev, inode, ctimeNS := statExtras(info)
	return FileIdentity{
		Dev:     dev,
		Inode:   inode,
		Size:    info.Size(),
		MtimeNS: info.ModTime().UnixNano(),
		CtimeNS: ctimeNS,
	}
}

func (a FileIdentity) Same(b FileIdentity) bool {
	if a.Size != b.Size || a.MtimeNS != b.MtimeNS {
		return false
	}
	if a.Inode != 0 && b.Inode != 0 && a.Inode != b.Inode {
		return false
	}
	if a.CtimeNS != 0 && b.CtimeNS != 0 && a.CtimeNS != b.CtimeNS {
		return false
	}
	return true
}
