//go:build kopiabench && !linux

package e2eproduction_test

import "testing"

func evictEpicWPageCache(t *testing.T, _ string) int64 {
	t.Helper()
	t.Fatal("the page cache can only be evicted on linux")

	return 0
}

func epicWDiskReadBytes(_ *testing.T) int64 { return 0 }
