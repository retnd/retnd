//go:build !linux && !darwin

package rclone

import "time"

const haveChangeTime = false

func changeTimeOf(string) (time.Time, bool) { return time.Time{}, false }
