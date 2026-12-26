//go:build darwin

package rclone

import (
	"os"
	"syscall"
	"time"
)

const haveChangeTime = true

func changeTimeOf(path string) (time.Time, bool) {
	st, err := os.Lstat(path)
	if err != nil {
		return time.Time{}, false
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(int64(raw.Ctimespec.Sec), int64(raw.Ctimespec.Nsec)), true
}
