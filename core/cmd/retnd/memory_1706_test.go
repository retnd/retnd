package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/obs"
)

const mib1706 = 1 << 20

type memoryRoot1706 struct {
	cgroupV2 string
	cgroupV1 string
	meminfo  string
}

func writeMemoryRoot1706(t *testing.T, files memoryRoot1706) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range map[string]string{
		"sys/fs/cgroup/memory.max":                   files.cgroupV2,
		"sys/fs/cgroup/memory/memory.limit_in_bytes": files.cgroupV1,
		"proc/meminfo":                               files.meminfo,
	} {
		if body == "" {
			continue
		}
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	return root
}

func meminfo1706(kib int64) string {
	return "MemTotal:       " + strconv.FormatInt(kib, 10) + " kB\nMemFree:         1000 kB\n"
}

func TestSoftMemoryLimit_1706_IsTheLargerOf256MiBAndHalfTheSmallerOfCgroupAndMemory(t *testing.T) {
	cases := []struct {
		name       string
		files      memoryRoot1706
		goMemLimit string
		wantSet    bool
		wantLimit  int64
		wantSource string
		wantMemory int64
	}{
		{"a cgroup v2 limit under the host's memory", memoryRoot1706{cgroupV2: "2147483648\n", meminfo: meminfo1706(16 * 1024 * 1024)}, "", true, 1024 * mib1706, "cgroup v2", 2048 * mib1706},
		{"a cgroup v2 max reads as no limit, so the host's memory decides", memoryRoot1706{cgroupV2: "max\n", meminfo: meminfo1706(4 * 1024 * 1024)}, "", true, 2048 * mib1706, "meminfo", 4096 * mib1706},
		{"a cgroup v1 limit", memoryRoot1706{cgroupV1: "1073741824\n"}, "", true, 512 * mib1706, "cgroup v1", 1024 * mib1706},
		{"the cgroup v1 unlimited sentinel reads as no limit", memoryRoot1706{cgroupV1: "9223372036854771712\n", meminfo: meminfo1706(2 * 1024 * 1024)}, "", true, 1024 * mib1706, "meminfo", 2048 * mib1706},
		{"meminfo alone", memoryRoot1706{meminfo: meminfo1706(8 * 1024 * 1024)}, "", true, 4096 * mib1706, "meminfo", 8192 * mib1706},
		{"a host smaller than the cgroup limit decides", memoryRoot1706{cgroupV2: "8589934592\n", meminfo: meminfo1706(2 * 1024 * 1024)}, "", true, 1024 * mib1706, "meminfo", 2048 * mib1706},
		{"a small container gets the 256 MiB floor", memoryRoot1706{cgroupV2: "268435456\n"}, "", true, 256 * mib1706, "cgroup v2", 256 * mib1706},
		{"nothing readable sets nothing", memoryRoot1706{}, "", false, 0, "none", 0},
		{"GOMEMLIMIT wins and is left alone", memoryRoot1706{cgroupV2: "2147483648\n"}, "300MiB", false, 300 * mib1706, "GOMEMLIMIT", 2048 * mib1706},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writeMemoryRoot1706(t, tc.files)

			var applied []int64
			got := applySoftMemoryLimit(root, func(key string) string {
				if key == "GOMEMLIMIT" {
					return tc.goMemLimit
				}
				return ""
			}, func(limit int64) int64 {
				if limit >= 0 {
					applied = append(applied, limit)
				}
				return 300 * mib1706
			})

			if tc.wantSet {
				if len(applied) != 1 || applied[0] != tc.wantLimit {
					t.Errorf("applied limits = %v, want exactly [%d]", applied, tc.wantLimit)
				}
			} else if len(applied) != 0 {
				t.Errorf("applied limits = %v, want none", applied)
			}
			if got.Limit != tc.wantLimit {
				t.Errorf("Limit = %d, want %d", got.Limit, tc.wantLimit)
			}
			if got.Source != tc.wantSource {
				t.Errorf("Source = %q, want %q", got.Source, tc.wantSource)
			}
			if got.MemoryBytes != tc.wantMemory {
				t.Errorf("MemoryBytes = %d, want %d", got.MemoryBytes, tc.wantMemory)
			}
		})
	}
}

func TestSoftMemoryLimit_1706_SaysHowManyEntriesTheMemoryCoversByTheMeasuredFormula(t *testing.T) {
	cases := []struct {
		memory   int64
		min, max int64
	}{
		{512 * mib1706, 383_000, 384_000},
		{1024 * mib1706, 1_132_000, 1_133_000},
		{250 * mib1706, 0, 0},
		{100 * mib1706, 0, 0},
		{0, 0, 0},
	}

	for _, tc := range cases {
		root := writeMemoryRoot1706(t, memoryRoot1706{cgroupV2: strconv.FormatInt(tc.memory, 10) + "\n"})
		if tc.memory == 0 {
			root = writeMemoryRoot1706(t, memoryRoot1706{})
		}
		got := applySoftMemoryLimit(root, func(string) string { return "" }, func(int64) int64 { return 0 })
		if got.Entries < tc.min || got.Entries > tc.max {
			t.Errorf("%d bytes of memory cover %d entries, want %d to %d", tc.memory, got.Entries, tc.min, tc.max)
		}
	}
}

func TestSoftMemoryLimit_1706_TheDaemonsStartLineCarriesTheLimitItsSourceAndTheEntriesItCovers(t *testing.T) {
	var out bytes.Buffer
	logger := obs.New(&out, obs.LevelInfo)

	logMemoryLimit(context.Background(), logger, memoryLimit{
		Limit:       512 * mib1706,
		Source:      "cgroup v2",
		MemoryBytes: 1024 * mib1706,
		Entries:     1_132_258,
	})

	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &line); err != nil {
		t.Fatalf("the start line is not one JSON object: %v\n%s", err, out.String())
	}
	if line["memory_limit_bytes"] != float64(512*mib1706) {
		t.Errorf("memory_limit_bytes = %v, want %d", line["memory_limit_bytes"], 512*mib1706)
	}
	if line["memory_limit_source"] != "cgroup v2" {
		t.Errorf("memory_limit_source = %v, want cgroup v2", line["memory_limit_source"])
	}
	if line["entries_fit"] != float64(1_132_258) {
		t.Errorf("entries_fit = %v, want 1132258", line["entries_fit"])
	}
	msg, _ := line["msg"].(string)
	for _, want := range []string{"512 MiB", "cgroup v2", "1,132,258"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the start line says %q, which does not name %q", msg, want)
		}
	}
}

func TestSoftMemoryLimit_1706_TheDaemonsStartLineSaysSoWhenNothingWasSet(t *testing.T) {
	var out bytes.Buffer
	logMemoryLimit(context.Background(), obs.New(&out, obs.LevelInfo), memoryLimit{Source: "none"})

	if !strings.Contains(out.String(), "no soft memory limit") {
		t.Errorf("a process that set no limit says nothing about it:\n%s", out.String())
	}
}

func TestMemoryCost_1706_TheEngineFlagSaysWhatTheIncrementalEngineNeeds(t *testing.T) {
	flag := declareBackupSetFlags().fs.Lookup("engine")
	if flag == nil {
		t.Fatal("backup-set has no --engine flag")
	}
	for _, want := range []string{"250 MiB of memory", "0.7 KiB for every file and directory"} {
		if !strings.Contains(flag.Usage, want) {
			t.Errorf("--engine says %q, which does not name %q", flag.Usage, want)
		}
	}
}

func TestMemoryCost_1706_ATwinPlanSaysWhatTheFirstRunNeedsInMemory(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)

	code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath))
	if code != exitOK {
		t.Fatalf("backup-set twin exited %d, want %d\nstderr: %s", code, exitOK, stderr)
	}
	if !strings.Contains(stdout, "needs about 250 MiB of memory plus 0.7 KiB for every file and directory in the tree") {
		t.Errorf("the plan does not say what the incremental set needs in memory:\n%s", stdout)
	}
}
