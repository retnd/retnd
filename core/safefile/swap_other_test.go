//go:build unix && !linux

package safefile

import "os"

func swapLoop(path, spare string) {
	for {
		_ = os.Rename(path, spare+".tmp")
		_ = os.Rename(spare, path)
		_ = os.Rename(spare+".tmp", spare)
	}
}
