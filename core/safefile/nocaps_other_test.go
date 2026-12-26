//go:build unix && !linux

package safefile

import "errors"

func dropCapabilities() error { return errors.New("not supported here") }
