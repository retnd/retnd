//go:build kopiabench

package e2eproduction_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func evictEpicWPageCache(t *testing.T, dir string) int64 {
	t.Helper()

	root, err := os.Open(dir)
	if err != nil {
		t.Fatalf("opening %s: %v", dir, err)
	}

	if err := unix.Syncfs(int(root.Fd())); err != nil {
		t.Fatalf("flushing the filesystem under %s: %v", dir, err)
	}

	if err := root.Close(); err != nil {
		t.Fatalf("closing %s: %v", dir, err)
	}

	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}

		f, err := os.Open(path)
		if err != nil {
			return err
		}

		if err := unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
			_ = f.Close()

			return fmt.Errorf("evicting %s: %w", path, err)
		}

		return f.Close()
	})
	if err != nil {
		t.Fatalf("evicting the page cache under %s: %v", dir, err)
	}

	left, err := epicWCgroupStat(epicWCgroupDir, "memory.stat", "file")
	if err != nil {
		t.Fatalf("reading what the page cache still holds: %v", err)
	}

	return left
}

func epicWDiskReadBytes(t *testing.T) int64 {
	t.Helper()

	raw, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Fatalf("reading what this process took off the disk: %v", err)
	}

	for line := range strings.Lines(string(raw)) {
		var read int64
		if n, _ := fmt.Sscanf(line, "read_bytes: %d", &read); n == 1 {
			return read
		}
	}

	t.Fatal("/proc/self/io has no read_bytes line")

	return 0
}
