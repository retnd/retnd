//go:build unix

package safefile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const noFollowFlags = syscall.O_NOFOLLOW | syscall.O_CLOEXEC

func isLinkRefusal(err error) bool {
	return errors.Is(err, syscall.ELOOP)
}

func ownedByUs(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

func CheckLink(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	linkStat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	trusted := map[uint32]bool{0: true, uint32(os.Geteuid()): true}
	if parent, err := os.Stat(filepath.Dir(filepath.Dir(path))); err == nil {
		if st, ok := parent.Sys().(*syscall.Stat_t); ok {
			trusted[st.Uid] = true
		}
	}
	if trusted[linkStat.Uid] {
		return nil
	}
	return fmt.Errorf("%w: %s is a link owned by user %d, who is neither root, the user running retnd, nor the owner of the folder above the state folder; if the service user made this link and you are running retnd as root, run retnd as that user instead, or replace the link with the file; otherwise remove the link", ErrSymlink, path, linkStat.Uid)
}
