package e2eproduction_test

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	epicWCappedMemoryMax = int64(2 << 30)

	epicWCappedOnMercury = "capped-2gib-"
	epicWCappedOnHigara  = "higara-2gib-"

	epicWFinished = "finished"
	epicWKilled   = "killed"
	epicWFailed   = "failed"
)

var epicWCappedNames = []string{"wide-1m", "wide-3m"}

var epicWCappedGroups = []struct{ prefix, workload, label string }{
	{epicWCappedOnMercury + "before-1875-", epicWCappedNames[0], "`wide-1m` before #1875"},
	{epicWCappedOnMercury, epicWCappedNames[0], "`wide-1m` with #1875"},
	{epicWCappedOnMercury, epicWCappedNames[1], "`wide-3m` with #1875"},
}

type epicWCappedPhase struct {
	Name          string  `json:"name"`
	Seconds       float64 `json:"seconds"`
	AnonPeakBytes int64   `json:"anon_peak_bytes"`
}

type epicWCappedRecord struct {
	Workload            string             `json:"workload"`
	Files               int                `json:"files"`
	Directories         int                `json:"directories"`
	FileBytes           int                `json:"file_bytes"`
	Iteration           int                `json:"iteration"`
	Commit              string             `json:"commit"`
	Host                string             `json:"host"`
	Disk                string             `json:"disk"`
	MemoryMaxBytes      int64              `json:"memory_max_bytes"`
	SwapMaxBytes        int64              `json:"swap_max_bytes"`
	Outcome             string             `json:"outcome"`
	Phase               string             `json:"phase"`
	Exit                string             `json:"exit"`
	OOMKills            int64              `json:"oom_kills"`
	LimitHits           int64              `json:"limit_hits"`
	PeakRSSBytes        int64              `json:"peak_rss_bytes"`
	AnonPeakBytes       int64              `json:"anon_peak_bytes"`
	CgroupPeakBytes     int64              `json:"cgroup_peak_bytes"`
	SupervisorPeakBytes int64              `json:"supervisor_peak_rss_bytes"`
	Phases              []epicWCappedPhase `json:"phases"`
	Run                 json.RawMessage    `json:"run,omitempty"`
}

func epicWCappedRecords(t *testing.T, prefix, workload string) []epicWCappedRecord {
	t.Helper()

	path := epicWRecordsDir + prefix + workload + ".jsonl"

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the runs inside 2 GiB are not in the repository: %v", err)
	}

	var records []epicWCappedRecord

	for line := range strings.Lines(string(raw)) {
		var rec epicWCappedRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		records = append(records, rec)
	}

	if len(records) == 0 {
		t.Fatalf("%s holds no records", path)
	}

	return records
}

func epicWSpread(records []epicWCappedRecord, value func(epicWCappedRecord) int64) (median, lowest, highest int64) {
	values := make([]int64, 0, len(records))
	for _, rec := range records {
		values = append(values, value(rec))
	}

	slices.Sort(values)

	return values[len(values)/2], values[0], values[len(values)-1]
}

func epicWPeakRSS(rec epicWCappedRecord) int64 { return rec.PeakRSSBytes }

func TestEveryCappedRunHadTwoGiBAndNoSwapAndSaysHowItEnded_1873(t *testing.T) {
	for _, group := range epicWCappedGroups {
		workload := group.workload
		records := epicWCappedRecords(t, group.prefix, workload)

		for i, rec := range records {
			if rec.Host != "MERCURY" || rec.Commit != records[0].Commit {
				t.Errorf("run %d of %s is from %s at %s; one file holds the MERCURY runs of one commit", rec.Iteration, workload, rec.Host, rec.Commit)
			}

			if rec.Workload != workload || rec.Iteration != i+1 {
				t.Errorf("record %d of %s is run %d of %s; the runs are committed in order with none left out", i+1, workload, rec.Iteration, rec.Workload)
			}

			if rec.MemoryMaxBytes != epicWCappedMemoryMax || rec.SwapMaxBytes != 0 {
				t.Errorf("run %d of %s had %d bytes of memory and %d of swap; it needs %d and none", rec.Iteration, workload, rec.MemoryMaxBytes, rec.SwapMaxBytes, epicWCappedMemoryMax)
			}

			switch rec.Outcome {
			case epicWFinished:
				if len(rec.Run) == 0 || rec.OOMKills != 0 {
					t.Errorf("run %d of %s says it finished with %d kills and %d bytes of counters", rec.Iteration, workload, rec.OOMKills, len(rec.Run))
				}
			case epicWKilled:
				if rec.OOMKills == 0 || rec.Phase == "" {
					t.Errorf("run %d of %s says it was killed in phase %q with %d kernel kills", rec.Iteration, workload, rec.Phase, rec.OOMKills)
				}
			default:
				t.Errorf("run %d of %s ended %q (%s), which is neither finished nor killed by the kernel", rec.Iteration, workload, rec.Outcome, rec.Exit)
			}
		}
	}
}

func TestTheSpinningDiskRunsReadTheSourceOffTheDiskAndTheDocQuotesThem_1873(t *testing.T) {
	doc := epicWRead(t, epicWDocPath)

	for _, workload := range []string{"wide-100k", "wide-1m"} {
		for _, rec := range epicWCappedRecords(t, epicWCappedOnHigara, workload) {
			if rec.Host != "HIGARA" || rec.MemoryMaxBytes != epicWCappedMemoryMax || rec.SwapMaxBytes != 0 {
				t.Errorf("the %s record is from %s with %d bytes of memory and %d of swap", workload, rec.Host, rec.MemoryMaxBytes, rec.SwapMaxBytes)
			}

			if rec.Outcome != epicWFinished {
				t.Fatalf("the %s run on HIGARA ended %q in %q", workload, rec.Outcome, rec.Phase)
			}

			var run struct {
				Architecture string `json:"goarch"`
				Phases       []struct {
					Seconds       float64 `json:"seconds"`
					DiskReadBytes int64   `json:"disk_read_bytes"`
				} `json:"phases"`
			}
			if err := json.Unmarshal(rec.Run, &run); err != nil {
				t.Fatalf("the counters of %s on HIGARA: %v", workload, err)
			}

			logical := int64(rec.Files) * int64(rec.FileBytes)
			row := fmt.Sprintf("| `%s` |", workload)

			for i, phase := range run.Phases {
				if i < 2 && phase.DiskReadBytes < logical {
					t.Errorf("run %d of %s took %d bytes off the disk for a %d byte source, so the page cache served the rest", i+1, workload, phase.DiskReadBytes, logical)
				}

				row += fmt.Sprintf(" %.0f |", phase.Seconds)
			}

			row += fmt.Sprintf(" %d |", rec.PeakRSSBytes)

			if run.Architecture != "amd64" || !strings.Contains(doc, row) {
				t.Errorf("%s does not carry the %s row the HIGARA record holds for %s:\n%s", epicWDocPath, run.Architecture, workload, row)
			}

			if !strings.Contains(doc, rec.Commit[:9]) {
				t.Errorf("%s does not name %s, the commit measured on HIGARA", epicWDocPath, rec.Commit[:9])
			}
		}
	}
}

func TestTheBaselineDocQuotesTheCappedRuns_1873(t *testing.T) {
	doc := epicWRead(t, epicWDocPath)

	for _, group := range epicWCappedGroups {
		records := epicWCappedRecords(t, group.prefix, group.workload)

		killed := 0

		for _, rec := range records {
			if rec.Outcome == epicWKilled {
				killed++
			}
		}

		row := fmt.Sprintf("| %s | %d | %d | %d |", group.label, len(records), len(records)-killed, killed)

		for _, value := range []func(epicWCappedRecord) int64{
			epicWPeakRSS,
			func(rec epicWCappedRecord) int64 { return rec.AnonPeakBytes },
			func(rec epicWCappedRecord) int64 { return rec.CgroupPeakBytes },
		} {
			median, lowest, highest := epicWSpread(records, value)
			row += fmt.Sprintf(" %d (%d to %d) |", median, lowest, highest)
		}

		if !strings.Contains(doc, row) {
			t.Errorf("%s does not carry the row the records hold for %s:\n%s", epicWDocPath, group.label, row)
		}

		seconds, anon := "| "+group.label+" |", "| "+group.label+" |"

		for _, name := range []string{"first_run", "steady_run", "retention_apply", "maintenance_window", "restore"} {
			var took, held []float64

			for _, rec := range records {
				for _, phase := range rec.Phases {
					if phase.Name == name {
						took = append(took, phase.Seconds)
						held = append(held, float64(phase.AnonPeakBytes)/epicWBytesPerMiB)
					}
				}
			}

			if len(took) == 0 {
				t.Fatalf("no run of %s got through %s", group.label, name)
			}

			slices.Sort(took)
			slices.Sort(held)

			seconds += fmt.Sprintf(" %.0f |", took[len(took)/2])
			anon += fmt.Sprintf(" %.0f |", held[len(held)/2])
		}

		for _, want := range []string{seconds, anon} {
			if !strings.Contains(doc, want) {
				t.Errorf("%s does not carry the phases the records hold for %s:\n%s", epicWDocPath, group.label, want)
			}
		}

		if commit := records[0].Commit; !strings.Contains(doc, commit[:9]) {
			t.Errorf("%s does not name %s, the commit the runs inside 2 GiB measured", epicWDocPath, commit[:9])
		}
	}
}

func TestTheEngineDocSaysWhatTheCappedRunsShowed_1873(t *testing.T) {
	doc := strings.Join(strings.Fields(epicWRead(t, epicWEngineDocPath)), " ")

	for _, group := range epicWCappedGroups {
		records := epicWCappedRecords(t, group.prefix, group.workload)

		finished := 0

		for _, rec := range records {
			if rec.Outcome == epicWFinished {
				finished++
			}
		}

		_, lowest, highest := epicWSpread(records, epicWPeakRSS)

		want := fmt.Sprintf("%d of %d runs finished, peaking at %.0f to %.0f MiB", finished, len(records), float64(lowest)/epicWBytesPerMiB, float64(highest)/epicWBytesPerMiB)
		if !strings.Contains(doc, want) {
			t.Errorf("%s does not say %q for %s, which is what the records hold", epicWEngineDocPath, want, group.label)
		}
	}

	if banned := "nobody has run 3 million entries"; strings.Contains(doc, banned) {
		t.Errorf("%s still says %q", epicWEngineDocPath, banned)
	}
}
