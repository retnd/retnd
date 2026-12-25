package drives

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

const diskstatsSectorBytes = 512

type Counters struct {
	ReadOps      uint64
	WriteOps     uint64
	ReadBytes    uint64
	WrittenBytes uint64
}

type Rates struct {
	ReadBytesPerSecond  float64
	WriteBytesPerSecond float64
	ReadOpsPerSecond    float64
	WriteOpsPerSecond   float64
}

func ParseDiskstats(data string) map[string]Counters {
	out := map[string]Counters{}
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		reads, e1 := strconv.ParseUint(f[3], 10, 64)
		readSectors, e2 := strconv.ParseUint(f[5], 10, 64)
		writes, e3 := strconv.ParseUint(f[7], 10, 64)
		writeSectors, e4 := strconv.ParseUint(f[9], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			continue
		}
		out[f[2]] = Counters{
			ReadOps:      reads,
			WriteOps:     writes,
			ReadBytes:    readSectors * diskstatsSectorBytes,
			WrittenBytes: writeSectors * diskstatsSectorBytes,
		}
	}
	return out
}

func SumPhysical(stats map[string]Counters, drives []string) Counters {
	seen := map[string]bool{}
	names := append([]string(nil), drives...)
	sort.Strings(names)
	var total Counters
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		c, ok := stats[n]
		if !ok {
			continue
		}
		total.ReadOps += c.ReadOps
		total.WriteOps += c.WriteOps
		total.ReadBytes += c.ReadBytes
		total.WrittenBytes += c.WrittenBytes
	}
	return total
}

func RatesBetween(prev, cur Counters, elapsed time.Duration) (Rates, bool) {
	if elapsed <= 0 || cur.ReadBytes < prev.ReadBytes || cur.WrittenBytes < prev.WrittenBytes ||
		cur.ReadOps < prev.ReadOps || cur.WriteOps < prev.WriteOps {
		return Rates{}, false
	}
	s := elapsed.Seconds()
	return Rates{
		ReadBytesPerSecond:  float64(cur.ReadBytes-prev.ReadBytes) / s,
		WriteBytesPerSecond: float64(cur.WrittenBytes-prev.WrittenBytes) / s,
		ReadOpsPerSecond:    float64(cur.ReadOps-prev.ReadOps) / s,
		WriteOpsPerSecond:   float64(cur.WriteOps-prev.WriteOps) / s,
	}, true
}
