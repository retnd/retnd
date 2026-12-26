package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/retnd/retnd/core/internal/obs"
)

const (
	softMemoryFloorBytes = 256 << 20
	memoryBaseBytes      = 250 << 20
	memoryTenthsPerEntry = 7168
	cgroupUnlimitedBytes = 1 << 60
	cgroupV2LimitFile    = "sys/fs/cgroup/memory.max"
	cgroupV1LimitFile    = "sys/fs/cgroup/memory/memory.limit_in_bytes"
	meminfoFile          = "proc/meminfo"
	sourceCgroupV2       = "cgroup v2"
	sourceCgroupV1       = "cgroup v1"
	sourceMeminfo        = "meminfo"
	sourceGoMemLimit     = "GOMEMLIMIT"
	sourceNone           = "none"
)

type memoryLimit struct {
	Limit       int64
	Source      string
	MemoryBytes int64
	Entries     int64
}

var startMemoryLimit memoryLimit

func applySoftMemoryLimit(root string, getenv func(string) string, setLimit func(int64) int64) memoryLimit {
	memory, source := availableMemory(root)

	result := memoryLimit{Source: sourceNone, MemoryBytes: memory}
	if memory > memoryBaseBytes {
		result.Entries = (memory - memoryBaseBytes) * 10 / memoryTenthsPerEntry
	}

	if getenv("GOMEMLIMIT") != "" {
		result.Limit = setLimit(-1)
		result.Source = sourceGoMemLimit

		return result
	}

	if memory == 0 {
		return result
	}

	result.Limit = max(softMemoryFloorBytes, memory/2)
	result.Source = source
	setLimit(result.Limit)

	return result
}

func availableMemory(root string) (bytes int64, source string) {
	candidates := []struct {
		source string
		bytes  int64
	}{
		{sourceCgroupV2, readLimitFile(filepath.Join(root, cgroupV2LimitFile))},
		{sourceCgroupV1, readLimitFile(filepath.Join(root, cgroupV1LimitFile))},
		{sourceMeminfo, readMemTotal(filepath.Join(root, meminfoFile))},
	}

	for _, c := range candidates {
		if c.bytes > 0 && (bytes == 0 || c.bytes < bytes) {
			bytes, source = c.bytes, c.source
		}
	}

	return bytes, source
}

func readLimitFile(path string) int64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}

	value, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || value <= 0 || value >= cgroupUnlimitedBytes {
		return 0
	}

	return value
}

func readMemTotal(path string) int64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}

	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			kib, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || kib <= 0 {
				return 0
			}

			return kib * 1024
		}
	}

	return 0
}

func logMemoryLimit(ctx context.Context, l *obs.Logger, m memoryLimit) {
	if m.Limit == 0 {
		l.Event(ctx, obs.LevelInfo, obs.EventStartup,
			"no soft memory limit set: neither the container's memory nor the host's could be read, so the collector runs at its default",
			slog.String("memory_limit_source", m.Source),
		)

		return
	}

	msg := fmt.Sprintf("soft memory limit %d MiB from %s", m.Limit>>20, m.Source)
	if m.MemoryBytes > 0 {
		msg += fmt.Sprintf(", with %d MiB of memory, which fits about %s files and directories at about 250 MiB plus 0.7 KiB each",
			m.MemoryBytes>>20, groupThousands(m.Entries))
	}

	l.Event(ctx, obs.LevelInfo, obs.EventStartup, msg,
		slog.Int64("memory_limit_bytes", m.Limit),
		slog.String("memory_limit_source", m.Source),
		slog.Int64("memory_bytes", m.MemoryBytes),
		slog.Int64("entries_fit", m.Entries),
	)
}

func groupThousands(n int64) string {
	digits := strconv.FormatInt(n, 10)

	var grouped strings.Builder

	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteByte(',')
		}

		grouped.WriteRune(digit)
	}

	return grouped.String()
}
