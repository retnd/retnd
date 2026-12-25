package state

import (
	"context"
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }

func TestDriveReadingsRoundTripWithNullsKept(t *testing.T) {
	j, _ := openJournal(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	pass := true
	wear := 2.0
	full := DriveReading{
		Device: "nvme0n1", Serial: "S1", Model: "Samsung SSD 970 EVO Plus 250GB", Kind: "nvme", Source: "smartctl", TakenAt: at,
		SizeBytes: i64(250059350016), PowerOnHours: i64(3149), TemperatureC: i64(35), HealthPassed: &pass, WearUsedPercent: &wear,
		ReadBytes: i64(1036817408000), WrittenBytes: i64(1008363008000), ReadOps: i64(13927240), WriteOps: i64(88382369),
		MediaErrors: i64(0),
	}
	if err := j.RecordDriveReading(ctx, full); err != nil {
		t.Fatal(err)
	}
	got, err := j.DriveReadings(ctx, "nvme0n1", "S1", at.Add(-time.Hour))
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	r := got[0]
	if *r.WrittenBytes != 1008363008000 || *r.HealthPassed != true || *r.WearUsedPercent != 2 || !r.TakenAt.Equal(at) {
		t.Fatalf("%+v", r)
	}
	if r.ReallocatedSectors != nil || r.PendingSectors != nil {
		t.Fatal("a value the drive did not report must stay absent, not become 0")
	}
}

func TestDriveReadingsAreKeptPerSerialSoASwappedDriveStartsAFreshSeries(t *testing.T) {
	j, _ := openJournal(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	for i, serial := range []string{"OLD", "OLD", "NEW"} {
		err := j.RecordDriveReading(ctx, DriveReading{Device: "sda", Serial: serial, Kind: "ssd", Source: "smartctl",
			TakenAt: at.Add(time.Duration(i) * 24 * time.Hour), WrittenBytes: i64(int64(i))})
		if err != nil {
			t.Fatal(err)
		}
	}
	old, _ := j.DriveReadings(ctx, "sda", "OLD", at.Add(-time.Hour))
	fresh, _ := j.DriveReadings(ctx, "sda", "NEW", at.Add(-time.Hour))
	if len(old) != 2 || len(fresh) != 1 {
		t.Fatalf("old %d fresh %d", len(old), len(fresh))
	}
	latest, err := j.LatestDriveReadings(ctx)
	if err != nil || len(latest) != 1 || latest[0].Serial != "NEW" {
		t.Fatalf("%+v %v", latest, err)
	}
}

func TestDriveReadingsSinceAndPrune(t *testing.T) {
	j, _ := openJournal(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	for d := 0; d < 10; d++ {
		if err := j.RecordDriveReading(ctx, DriveReading{Device: "sda", Kind: "ssd", Source: "smartctl", TakenAt: at.Add(time.Duration(d) * 24 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := j.DriveReadings(ctx, "sda", "", at.Add(5*24*time.Hour))
	if len(got) != 5 {
		t.Fatalf("since: %d", len(got))
	}
	n, err := j.PruneDriveReadings(ctx, at.Add(3*24*time.Hour))
	if err != nil || n != 3 {
		t.Fatalf("pruned %d %v", n, err)
	}
}

func TestDriveReadingNeedsItsIdentity(t *testing.T) {
	j, _ := openJournal(t)
	if err := j.RecordDriveReading(context.Background(), DriveReading{Kind: "ssd", Source: "smartctl", TakenAt: time.Now()}); err == nil {
		t.Fatal("a reading with no device must be refused")
	}
}
