package localread

import "golang.org/x/sys/unix"

const idleIOSupported = true

const (
	ioprioWhoProcess = 1
	ioprioClassIdle  = 3
	ioprioClassShift = 13
)

func setIdleIOPriority() bool {
	_, _, errno := unix.Syscall(unix.SYS_IOPRIO_SET, ioprioWhoProcess, 0, ioprioClassIdle<<ioprioClassShift)
	return errno == 0
}
