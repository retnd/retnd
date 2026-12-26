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

	epicWFinished = "finished"
	epicWKilled   = "killed"
	epicWFailed   = "failed"
)

var epicWCappedNames = []string{"wide-1m", "wide-3m"}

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

func epicWCappedRecords(t *testing.T, workload string) []epicWCappedRecord {
	t.Helper()

	path := epicWRecordsDir + "capped-2gib-" + workload + ".jsonl"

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
	commits := map[string]bool{}

	for _, workload := range epicWCappedNames {
		for i, rec := range epicWCappedRecords(t, workload) {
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

			commits[rec.Commit] = true
		}
	}

	if len(commits) != 1 {
		t.Errorf("the runs inside 2 GiB come from %d commits; they have to measure one", len(commits))
	}
}

func TestTheBaselineDocQuotesTheCappedRuns_1873(t *testing.T) {
	doc := epicWRead(t, epicWDocPath)

	for _, workload := range epicWCappedNames {
		records := epicWCappedRecords(t, workload)

		killed := 0

		for _, rec := range records {
			if rec.Outcome == epicWKilled {
				killed++
			}
		}

		row := fmt.Sprintf("| `%s` | %d | %d | %d |", workload, len(records), len(records)-killed, killed)

		for _, value := range []func(epicWCappedRecord) int64{
			epicWPeakRSS,
			func(rec epicWCappedRecord) int64 { return rec.AnonPeakBytes },
			func(rec epicWCappedRecord) int64 { return rec.CgroupPeakBytes },
		} {
			median, lowest, highest := epicWSpread(records, value)
			row += fmt.Sprintf(" %d (%d to %d) |", median, lowest, highest)
		}

		if !strings.Contains(doc, row) {
			t.Errorf("%s does not carry the row the records hold for %s:\n%s", epicWDocPath, workload, row)
		}

		if commit := records[0].Commit; !strings.Contains(doc, commit[:9]) {
			t.Errorf("%s does not name %s, the commit the runs inside 2 GiB measured", epicWDocPath, commit[:9])
		}
	}
}

func TestTheEngineDocSaysWhatTheCappedRunsShowed_1873(t *testing.T) {
	doc := strings.Join(strings.Fields(epicWRead(t, epicWEngineDocPath)), " ")

	for _, workload := range epicWCappedNames {
		records := epicWCappedRecords(t, workload)

		finished := 0

		for _, rec := range records {
			if rec.Outcome == epicWFinished {
				finished++
			}
		}

		_, lowest, highest := epicWSpread(records, epicWPeakRSS)

		want := fmt.Sprintf("%d of %d runs finished, peaking at %d to %d MiB", finished, len(records), lowest>>20, highest>>20)
		if !strings.Contains(doc, want) {
			t.Errorf("%s does not say %q for %s, which is what the records hold", epicWEngineDocPath, want, workload)
		}
	}

	if banned := "nobody has run 3 million entries"; strings.Contains(doc, banned) {
		t.Errorf("%s still says %q", epicWEngineDocPath, banned)
	}
}
