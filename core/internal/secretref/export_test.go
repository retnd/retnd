package secretref

import "time"

func SetCommandTimeout(d time.Duration) func() {
	old := commandTimeout
	commandTimeout = d
	return func() { commandTimeout = old }
}
