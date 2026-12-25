//go:build !linux

package localread

const idleIOSupported = false

func setIdleIOPriority() bool { return false }
