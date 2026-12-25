package drives

import (
	"testing"
	"time"
)

const diskstatsSample = `   8       0 sda 1000 10 20000 300 500 5 8000 200 0 400 500 0 0 0 0 0 0
   8       1 sda1 1000 10 20000 300 500 5 8000 200 0 400 500 0 0 0 0 0 0
   8      16 sdb 40 0 800 10 20 0 160 5 0 15 15 0 0 0 0 0 0
 253       0 dm-0 1000 0 20000 300 500 0 8000 200 0 400 500 0 0 0 0 0 0
   9       0 md0 1040 0 20800 310 520 0 8160 205 0 415 515 0 0 0 0 0 0
 259       0 nvme0n1 7 0 56 1 3 0 24 1 0 2 2 0 0 0 0 0 0
`

func TestParseDiskstatsConvertsSectorsToBytes(t *testing.T) {
	stats := ParseDiskstats(diskstatsSample)
	sda := stats["sda"]
	if sda.ReadOps != 1000 || sda.WriteOps != 500 || sda.ReadBytes != 20000*512 || sda.WrittenBytes != 8000*512 {
		t.Fatalf("%+v", sda)
	}
	if len(stats) != 6 {
		t.Fatalf("%d rows", len(stats))
	}
}

func TestSumPhysicalCountsEachDriveOnceAndNeverALayer(t *testing.T) {
	stats := ParseDiskstats(diskstatsSample)
	got := SumPhysical(stats, []string{"sda", "sdb", "sda"})
	want := Counters{
		ReadOps:      1040,
		WriteOps:     520,
		ReadBytes:    (20000 + 800) * 512,
		WrittenBytes: (8000 + 160) * 512,
	}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestRatesBetween(t *testing.T) {
	prev := Counters{ReadOps: 100, WriteOps: 50, ReadBytes: 1000, WrittenBytes: 2000}
	cur := Counters{ReadOps: 400, WriteOps: 80, ReadBytes: 7000, WrittenBytes: 2600}
	r, ok := RatesBetween(prev, cur, 60*time.Second)
	if !ok || r.ReadBytesPerSecond != 100 || r.WriteBytesPerSecond != 10 || r.ReadOpsPerSecond != 5 || r.WriteOpsPerSecond != 0.5 {
		t.Fatalf("%+v %v", r, ok)
	}
}

func TestRatesBetweenRefusesACounterThatWentBackwards(t *testing.T) {
	prev := Counters{ReadBytes: 1000}
	cur := Counters{ReadBytes: 10}
	if _, ok := RatesBetween(prev, cur, time.Minute); ok {
		t.Fatal("a reboot or a swapped drive is not a negative rate")
	}
	if _, ok := RatesBetween(prev, prev, 0); ok {
		t.Fatal("no time elapsed")
	}
}
