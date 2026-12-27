package snapshotmemory

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

const (
	baseBytes          = int64(250) << 20
	tenthKiBPerEntry   = int64(7)
	unlimitedFromBytes = int64(1) << 58
)

type Limit struct {
	Bytes  int64
	Source string
}

func Estimate(entries int64) int64 {
	return baseBytes + (entries*tenthKiBPerEntry*1024+9)/10
}

func Capacity(limitBytes int64) int64 {
	return max(0, (limitBytes-baseBytes)*10/(tenthKiBPerEntry*1024))
}

func ReadLimit(root fs.FS) (Limit, bool) {
	var smallest Limit
	consider := func(bytes int64, name string) {
		if bytes < unlimitedFromBytes && (smallest.Source == "" || bytes < smallest.Bytes) {
			smallest = Limit{Bytes: bytes, Source: "/" + name}
		}
	}

	for _, name := range containerLimitFiles(root) {
		raw, err := fs.ReadFile(root, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Limit{}, false
		}
		text := strings.TrimSpace(string(raw))
		if text == "max" {
			continue
		}
		bytes, err := strconv.ParseInt(text, 10, 64)
		if err != nil || bytes < 0 {
			return Limit{}, false
		}
		consider(bytes, name)
	}

	const hostFile = "proc/meminfo"
	raw, err := fs.ReadFile(root, hostFile)
	if err == nil {
		total, ok := hostTotal(raw)
		if !ok {
			return Limit{}, false
		}
		consider(total, hostFile)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Limit{}, false
	}

	return smallest, smallest.Source != ""
}

func containerLimitFiles(root fs.FS) []string {
	unified, memory := "/", "/"
	if raw, err := fs.ReadFile(root, "proc/self/cgroup"); err == nil {
		lines := bufio.NewScanner(bytes.NewReader(raw))
		for lines.Scan() {
			fields := strings.SplitN(lines.Text(), ":", 3)
			if len(fields) != 3 {
				continue
			}
			if fields[0] == "0" && fields[1] == "" {
				unified = fields[2]
			}
			for controller := range strings.SplitSeq(fields[1], ",") {
				if controller == "memory" {
					memory = fields[2]
				}
			}
		}
	}

	var files []string
	for _, hierarchy := range []struct{ mount, group, file string }{
		{"sys/fs/cgroup", unified, "memory.max"},
		{"sys/fs/cgroup/memory", memory, "memory.limit_in_bytes"},
	} {
		for group := path.Clean("/" + hierarchy.group); ; group = path.Dir(group) {
			files = append(files, path.Join(hierarchy.mount, group, hierarchy.file))
			if group == "/" {
				break
			}
		}
	}

	return files
}

func hostTotal(meminfo []byte) (int64, bool) {
	lines := bufio.NewScanner(bytes.NewReader(meminfo))
	for lines.Scan() {
		value, found := strings.CutPrefix(lines.Text(), "MemTotal:")
		if !found {
			continue
		}
		kib, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)

		return kib * 1024, err == nil && kib > 0
	}

	return 0, false
}
