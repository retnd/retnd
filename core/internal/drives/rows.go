package drives

import (
	"strings"
	"time"

	"github.com/retnd/retnd/core/apicontract"
)

const (
	WarningYearsBelowOne     = "years_below_one"
	WarningPastRating        = "past_rating"
	WarningHealthFailing     = "health_failing"
	WarningWorkloadOverRated = "workload_over_rating"

	ReasonHardDisk     = "hard_disk"
	ReasonNotAvailable = "not_available"
)

type rowInput struct {
	now       time.Time
	device    Device
	sets      []string
	setting   *Setting
	reading   *Reading
	takenAt   time.Time
	history   []Sample
	table     *Table
	failed    map[string]string
	readEvery time.Duration
}

func retndShareMissing(why string) apicontract.DriveMissing {
	return apicontract.DriveMissing{What: "retnd_share", Why: "How much of this drive's use is retnd's own is not available: " + why + "."}
}

func unreachableRow(sp SetPath, reason string) apicontract.Drive {
	kind := string(KindUnknown)
	if reason == "network share" {
		kind = string(KindNetwork)
	}
	return apicontract.Drive{
		ID: "unmapped-" + sp.BackupSetID, Path: sp.Path, Kind: kind, Health: "unknown",
		Sets: []string{sp.BackupSetID}, Warnings: []apicontract.DriveWarning{},
		Missing: []apicontract.DriveMissing{
			{What: ReasonNotAvailable, Why: "The drive under this placement cannot be read: " + reason + "."},
			retndShareMissing("the volume cannot be mapped to a drive (" + reason + ")"),
		},
		YearsLeftReason: strp(ReasonNotAvailable),
	}
}

func classify(in rowInput) Kind {
	if in.device.Virtual {
		return KindVirtual
	}
	if in.reading != nil && (in.reading.Kind == KindNVMe || in.reading.Kind == KindSSD || in.reading.Kind == KindHDD || in.reading.Kind == KindVirtual) {
		return in.reading.Kind
	}
	switch {
	case strings.HasPrefix(in.device.Name, "nvme"):
		return KindNVMe
	case in.device.Rotational:
		return KindHDD
	case in.device.SizeBytes > 0:
		return KindSSD
	}
	return KindUnknown
}

func buildRow(in rowInput) apicontract.Drive {
	kind := classify(in)
	d := apicontract.Drive{
		ID: in.device.Name, Path: in.device.Path, Kind: string(kind), Health: "unknown",
		Model: in.device.Model, Sets: append([]string{}, in.sets...),
		Warnings: []apicontract.DriveWarning{}, Missing: []apicontract.DriveMissing{},
	}
	if in.device.SizeBytes > 0 {
		v := int64(in.device.SizeBytes)
		d.SizeBytes = &v
	}
	if kind == KindVirtual {
		d.Missing = append(d.Missing, apicontract.DriveMissing{What: ReasonNotAvailable, Why: "A virtual disk: the hypervisor presents it, so it has no wear, endurance or health log of its own to read."})
		d.YearsLeftReason = strp(ReasonNotAvailable)
		return d
	}
	if in.setting == nil {
		d.Missing = append(d.Missing, apicontract.DriveMissing{
			What:  "device_access",
			Why:   in.device.Path + " is not listed under drives.devices, so its health log is not read.",
			Allow: strp("Add " + in.device.Path + " to drives.devices and pass the device into the container."),
		})
		return d
	}
	if in.reading == nil {
		d.Missing = append(d.Missing, missingReading(in))
		return d
	}
	r := in.reading
	if r.Model != "" {
		d.Model = r.Model
	}
	if r.SizeBytes > 0 {
		v := int64(r.SizeBytes)
		d.SizeBytes = &v
	}
	d.ReadBytes, d.WrittenBytes = u64to(r.ReadBytes), u64to(r.WrittenBytes)
	d.ReadOps, d.WriteOps = u64to(r.ReadOps), u64to(r.WriteOps)
	if r.WearUsedPercent != nil && kind != KindHDD {
		v := int64(*r.WearUsedPercent + 0.5)
		d.WearUsed = &v
	}
	if r.PowerOnHours != nil {
		v := float64(*r.PowerOnHours) / 24
		d.PowerOnDays = &v
	}
	if r.TemperatureC != nil {
		v := int64(*r.TemperatureC)
		d.TemperatureC = &v
	}
	taken := in.takenAt.UTC().Format(time.RFC3339)
	d.LastGoodReadAt = &taken
	stale := in.readEvery > 0 && in.now.Sub(in.takenAt) > 2*in.readEvery
	if r.HealthPassed != nil {
		d.Health = "failing"
		if *r.HealthPassed {
			d.Health = "passed"
		}
		if stale && d.Health == "passed" {
			d.Health = "unknown"
		}
	}
	if why, failed := in.failed[in.setting.Path]; failed {
		d.Missing = append(d.Missing, apicontract.DriveMissing{
			What:  "smartctl",
			Why:   "The last attempt to read this drive failed (" + why + "), so what is shown is the reading taken at " + taken + ".",
			Allow: strp(failedReadingAllow(in.setting.Path)),
		})
	}
	if d.Health == "failing" {
		d.Warnings = append(d.Warnings, apicontract.DriveWarning{Code: WarningHealthFailing, Message: "The drive's own health check says it is failing."})
	}

	if kind == KindHDD {
		fillHardDisk(&d, in)
	} else {
		fillFlash(&d, in)
	}
	return d
}

func missingReading(in rowInput) apicontract.DriveMissing {
	reason := "No reading has been taken yet; the first one is taken when retnd starts and then every " + in.readEvery.String() + "."
	what := "smartctl"
	var allow *string
	if why, ok := in.failed[in.setting.Path]; ok {
		reason = why
		allow = strp(failedReadingAllow(in.setting.Path))
	}
	return apicontract.DriveMissing{What: what, Why: reason, Allow: allow}
}

func failedReadingAllow(path string) string {
	return "Pass " + path + " into the container with devices: and give it the SYS_RAWIO capability (SYS_ADMIN for NVMe), or have the host write smartctl --json output into drives.report_file."
}

func fillFlash(d *apicontract.Drive, in rowInput) {
	r := in.reading
	var entry *TableEntry
	if in.table != nil {
		if e, ok := in.table.Match(r.Model, r.SizeBytes); ok {
			entry = &e
		}
	}
	var written uint64
	if r.WrittenBytes != nil {
		written = *r.WrittenBytes
	}
	rating, ok := ChooseRating(RatingInput{SettingTBW: in.setting.RatedTBW, Entry: entry, WrittenBytes: written, WearUsedPercent: r.WearUsedPercent})
	if !ok || rating.TBWBytes == 0 {
		d.YearsLeftReason = strp(ReasonNoRating)
		d.Missing = append(d.Missing, apicontract.DriveMissing{
			What:  "rating",
			Why:   "No endurance rating is known for " + r.Model + ", and the wear percentage is not above " + "5% yet.",
			Allow: strp("Set rated_tbw for " + in.setting.Path + " under drives.devices."),
		})
		return
	}
	tbw := float64(rating.TBWBytes) / bytesPerTB
	d.RatingTbw = &tbw
	d.RatingSource = strp(rating.Source)
	if rating.SourceURL != "" {
		d.RatingSourceURL = strp(rating.SourceURL)
	}
	if r.WrittenBytes == nil {
		d.YearsLeftReason = strp(ReasonNotEnoughData)
		return
	}
	samples := in.history
	if len(samples) == 0 {
		samples = []Sample{{At: in.takenAt, WrittenBytes: written, PowerOnHours: r.PowerOnHours}}
	}
	est := EstimateYears(samples, rating.TBWBytes)
	if est.YearsMean == nil {
		d.YearsLeftReason = strp(est.Reason)
		return
	}
	basis := "lifetime_average"
	if est.Basis == BasisWeekly {
		basis = "weekly_writes"
	}
	d.YearsLeft = &apicontract.DriveYearsLeft{Mean: *est.YearsMean, Sd: est.YearsSD, Basis: basis, Weeks: int64(est.FullWeeks)}
	if est.Reason == ReasonPastRating {
		d.Warnings = append(d.Warnings, apicontract.DriveWarning{Code: WarningPastRating, Message: "The drive has written more than its rating. It may keep working, but it is past what the maker promises."})
		return
	}
	if *est.YearsMean < 1 {
		d.Warnings = append(d.Warnings, apicontract.DriveWarning{Code: WarningYearsBelowOne, Message: "At the current rate the rated endurance runs out in under a year."})
	}
}

func fillHardDisk(d *apicontract.Drive, in rowInput) {
	r := in.reading
	d.YearsLeftReason = strp(ReasonHardDisk)
	w := &apicontract.DriveWorkload{}
	if r.ReadBytes != nil && r.WrittenBytes != nil && r.PowerOnHours != nil && *r.PowerOnHours > 0 {
		perYear := float64(*r.ReadBytes+*r.WrittenBytes) / (float64(*r.PowerOnHours) / hoursPerYear) / bytesPerTB
		w.TbPerYear = &perYear
	}
	if in.table != nil {
		if e, ok := in.table.Match(r.Model, r.SizeBytes); ok && e.WorkloadTBPerYear != nil && *e.WorkloadTBPerYear > 0 {
			v := *e.WorkloadTBPerYear
			w.RatedTbPerYear = &v
			d.RatingSource = strp(RatingSourceTable)
			if e.SourceURL != "" {
				d.RatingSourceURL = strp(e.SourceURL)
			}
		}
	}
	d.Workload = w
	if w.TbPerYear != nil && w.RatedTbPerYear != nil && *w.TbPerYear > *w.RatedTbPerYear {
		d.Warnings = append(d.Warnings, apicontract.DriveWarning{Code: WarningWorkloadOverRated, Message: "This disk reads and writes more per year than the maker's workload rating."})
	}
}

func u64to(v *uint64) *int64 {
	if v == nil {
		return nil
	}
	n := int64(*v)
	return &n
}
