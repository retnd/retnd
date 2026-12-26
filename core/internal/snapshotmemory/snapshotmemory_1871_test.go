package snapshotmemory

import (
	"testing"
	"testing/fstest"
)

func machine(files map[string]string) fstest.MapFS {
	root := fstest.MapFS{}
	for name, body := range files {
		root[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return root
}

const eightGiBMeminfo = "MemTotal:        8388608 kB\nMemFree:          102400 kB\n"

func TestReadLimit_1871(t *testing.T) {
	const gib = int64(1) << 30
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  Limit
		known bool
	}{
		{
			name: "cgroup v2 limit below host memory",
			files: map[string]string{
				"proc/meminfo": eightGiBMeminfo, "proc/self/cgroup": "0::/\n",
				"sys/fs/cgroup/memory.max": "1073741824\n",
			},
			want: Limit{Bytes: gib, Source: "/sys/fs/cgroup/memory.max"}, known: true,
		},
		{
			name: "cgroup v2 max means no container limit",
			files: map[string]string{
				"proc/meminfo": eightGiBMeminfo, "proc/self/cgroup": "0::/\n",
				"sys/fs/cgroup/memory.max": "max\n",
			},
			want: Limit{Bytes: 8 * gib, Source: "/proc/meminfo"}, known: true,
		},
		{
			name: "cgroup v2 limit above host memory",
			files: map[string]string{
				"proc/meminfo": eightGiBMeminfo, "sys/fs/cgroup/memory.max": "17179869184\n",
			},
			want: Limit{Bytes: 8 * gib, Source: "/proc/meminfo"}, known: true,
		},
		{
			name: "cgroup v2 limit on a parent of the process's own group",
			files: map[string]string{
				"proc/meminfo": eightGiBMeminfo, "proc/self/cgroup": "0::/system.slice/retnd.service\n",
				"sys/fs/cgroup/system.slice/retnd.service/memory.max": "max\n",
				"sys/fs/cgroup/system.slice/memory.max":               "2147483648\n",
			},
			want: Limit{Bytes: 2 * gib, Source: "/sys/fs/cgroup/system.slice/memory.max"}, known: true,
		},
		{
			name: "cgroup v1 limit",
			files: map[string]string{
				"proc/meminfo": eightGiBMeminfo, "proc/self/cgroup": "5:cpu,cpuacct:/docker/abc\n4:memory:/docker/abc\n",
				"sys/fs/cgroup/memory/memory.limit_in_bytes": "536870912\n",
			},
			want: Limit{Bytes: gib / 2, Source: "/sys/fs/cgroup/memory/memory.limit_in_bytes"}, known: true,
		},
		{
			name: "cgroup v1 limit in the process's own group",
			files: map[string]string{
				"proc/meminfo": eightGiBMeminfo, "proc/self/cgroup": "4:memory:/docker/abc\n",
				"sys/fs/cgroup/memory/memory.limit_in_bytes":            "9223372036854771712\n",
				"sys/fs/cgroup/memory/docker/abc/memory.limit_in_bytes": "536870912\n",
			},
			want: Limit{Bytes: gib / 2, Source: "/sys/fs/cgroup/memory/docker/abc/memory.limit_in_bytes"}, known: true,
		},
		{
			name: "cgroup v1 unlimited and no host figure",
			files: map[string]string{
				"sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n",
			},
		},
		{
			name:  "host memory only",
			files: map[string]string{"proc/meminfo": eightGiBMeminfo},
			want:  Limit{Bytes: 8 * gib, Source: "/proc/meminfo"}, known: true,
		},
		{
			name:  "container limit only",
			files: map[string]string{"sys/fs/cgroup/memory.max": "1073741824\n"},
			want:  Limit{Bytes: gib, Source: "/sys/fs/cgroup/memory.max"}, known: true,
		},
		{name: "a machine with neither", files: map[string]string{}},
		{
			name:  "an unreadable container limit is not replaced by host memory",
			files: map[string]string{"proc/meminfo": eightGiBMeminfo, "sys/fs/cgroup/memory.max": "lots\n"},
		},
		{
			name:  "an unreadable host figure",
			files: map[string]string{"proc/meminfo": "MemTotal: many kB\n"},
		},
		{
			name:  "a host file with no total",
			files: map[string]string{"proc/meminfo": "MemFree: 12 kB\n"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, known := ReadLimit(machine(tc.files))
			if known != tc.known || got != tc.want {
				t.Fatalf("ReadLimit = %+v, %v; want %+v, %v", got, known, tc.want, tc.known)
			}
		})
	}
}

func TestEstimate_1871(t *testing.T) {
	const base = int64(250) << 20
	for entries, want := range map[int64]int64{
		0:         base,
		1:         base + 717,
		10:        base + 7168,
		100_000:   base + 71_680_000,
		1_000_000: base + 716_800_000,
	} {
		if got := Estimate(entries); got != want {
			t.Errorf("Estimate(%d) = %d, want %d", entries, got, want)
		}
	}
}

func TestCapacityIsTheLastCountWhoseEstimateFits_1871(t *testing.T) {
	for _, limit := range []int64{512 << 20, 1 << 30, 8 << 30, (250 << 20) + 716, (250 << 20) + 717, (250 << 20) + 1434} {
		fits := Capacity(limit)
		if Estimate(fits) > limit {
			t.Errorf("Capacity(%d) = %d, whose estimate %d does not fit", limit, fits, Estimate(fits))
		}
		if Estimate(fits+1) <= limit {
			t.Errorf("Capacity(%d) = %d, but one more still fits", limit, fits)
		}
	}
	for _, limit := range []int64{0, 100 << 20, 250 << 20} {
		if got := Capacity(limit); got != 0 {
			t.Errorf("Capacity(%d) = %d, want 0", limit, got)
		}
	}
}
