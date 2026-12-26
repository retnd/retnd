package e2eproduction_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
)

const (
	epicWRecordsDir  = "../../../docs/perf/epic-w-incremental/"
	epicWSpecPath    = "../../../docs/EPIC-W-incremental-by-default.md"
	epicWMatrixPath  = "../../../docs/conformance/epic-w-matrix.md"
	epicWReadmePath  = "../../../README.md"
	epicWMemoryTitle = "### Memory for a whole run"

	epicWBudgetWide1mMiB      = 1000
	epicWBudgetBytesPerEntry  = 0.75 * 1024
	epicWBytesPerMiB          = 1 << 20
	epicWIdleMemoryBase       = "250 MiB"
	epicWIdleMemoryPerEntry   = "0.7 KiB"
	epicWUnsupportedClaimNAS  = "which is the property that makes the engine usable on a NAS at all"
	epicWUnsupportedClaimFlat = "so peak memory does not grow with entry count"
)

type epicWMemoryRecord struct {
	FirstRun struct {
		Files       int64 `json:"files"`
		Directories int64 `json:"directories"`
	} `json:"first_run"`
	PeakRSSBytes int64 `json:"peak_rss_bytes"`
}

type epicWTimedRecord struct {
	FileBytes int64 `json:"file_bytes"`
	FirstRun  struct {
		Files           int64 `json:"files"`
		SourceBytesRead int64 `json:"source_bytes_read"`
	} `json:"first_run"`
	Phases []struct {
		Name    string  `json:"name"`
		Seconds float64 `json:"seconds"`
	} `json:"phases"`
	PeakRSSBytes int64 `json:"peak_rss_bytes"`
}

type epicWMemorySummary struct {
	median, lowest, highest int64
	entries                 int64
}

func epicWMemoryOf(t *testing.T, workload string) epicWMemorySummary {
	t.Helper()

	path := epicWRecordsDir + "records-" + workload + ".jsonl"

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("the recorded run is not in the repository: %v", err)
	}
	defer f.Close()

	var peaks []int64

	var entries int64

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)

	for scanner.Scan() {
		var rec epicWMemoryRecord
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		peaks = append(peaks, rec.PeakRSSBytes)
		entries = rec.FirstRun.Files + rec.FirstRun.Directories
	}

	if len(peaks) != 5 {
		t.Fatalf("%s holds %d records; the baseline is the median of five", path, len(peaks))
	}

	slices.Sort(peaks)

	return epicWMemorySummary{median: peaks[2], lowest: peaks[0], highest: peaks[4], entries: entries}
}

func epicWRead(t *testing.T, path string) string {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}

	return string(raw)
}

func TestTheRecordedMemoryStaysInsideTheBudget_1706(t *testing.T) {
	small := epicWMemoryOf(t, "wide-100k")
	large := epicWMemoryOf(t, "wide-1m")

	if limit := int64(epicWBudgetWide1mMiB) * epicWBytesPerMiB; large.median > limit {
		t.Errorf("wide-1m peaked at a median of %d bytes, over the budget of %d (1,000 MiB)", large.median, limit)
	}

	perEntry := float64(large.median-small.median) / float64(large.entries-small.entries)
	if perEntry > epicWBudgetBytesPerEntry {
		t.Errorf("memory grew by %.1f bytes per entry between wide-100k and wide-1m, over the budget of %.0f (0.75 KiB)", perEntry, epicWBudgetBytesPerEntry)
	}
}

func TestTheBaselineDocQuotesTheMemoryMediansTheRecordsHold_1706(t *testing.T) {
	doc := epicWRead(t, epicWDocPath)

	for _, workload := range epicWFullNames {
		m := epicWMemoryOf(t, workload)

		want := fmt.Sprintf("%d (%d to %d)", m.median, m.lowest, m.highest)
		if !strings.Contains(doc, want) {
			t.Errorf("%s does not quote %q for %s, which is what the records hold", epicWDocPath, want, workload)
		}
	}

	small := epicWMemoryOf(t, "wide-100k")
	large := epicWMemoryOf(t, "wide-1m")

	for _, want := range []string{
		fmt.Sprintf("%.0f MiB", float64(small.median)/epicWBytesPerMiB),
		fmt.Sprintf("%.0f MiB", float64(large.median)/epicWBytesPerMiB),
		fmt.Sprintf("%.2f KiB per entry", float64(large.median-small.median)/float64(large.entries-small.entries)/1024),
		fmt.Sprintf("%.1f times", float64(large.median)/float64(small.median)),
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("%s does not say %q, which is what the records hold", epicWDocPath, want)
		}
	}
}

func TestTheBaselineDocSaysTheFlatCriterionFailedAndNamesTheBudgetThatReplacesIt_1706(t *testing.T) {
	doc := strings.ToLower(epicWRead(t, epicWDocPath))

	for _, want := range []string{
		"the memory criterion failed",
		"within 1.5 times",
		"memory grows with the number of files",
		"wide-1m at or under 1,000 mib",
		"0.75 kib per entry",
		"is not in the gate",
		"a base of 240 mib",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("%s does not say %q", epicWDocPath, want)
		}
	}

	for _, banned := range []string{"not met", "cause is not known", "cause is being looked for", "not yet what the engine costs", "stays flat", "criterion is met"} {
		if strings.Contains(doc, banned) {
			t.Errorf("%s still says %q", epicWDocPath, banned)
		}
	}
}

func TestTheEngineDocStatesTheMemoryOfAWholeRunAndWhatHappensWhenItDoesNotFit_1706(t *testing.T) {
	doc := epicWRead(t, epicWEngineDocPath)

	_, section, found := strings.Cut(doc, epicWMemoryTitle)
	if !found {
		t.Fatalf("%s has no %q section", epicWEngineDocPath, epicWMemoryTitle)
	}

	section, _, _ = strings.Cut(section, "\n### ")

	for _, want := range []string{
		"about " + epicWIdleMemoryBase + " plus " + epicWIdleMemoryPerEntry + " for every file and directory",
		"| 100,000 | 298 MiB | measured |",
		"| 1,000,000 | 827 MiB | measured |",
		"| 3,000,000 | about 2.3 GiB | extrapolated |",
		"| 5,000,000 | about 3.6 GiB | extrapolated |",
		"| 10,000,000 | about 6.9 GiB | extrapolated |",
		"pending index",
		"maintenance",
		"buffer pool",
		"collector",
		"the kernel kills the process",
		"left consistent",
		"Nothing already stored is lost",
		"512 MiB covers about 200,000",
		"500,000",
		"a million wants 2 GiB",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the %q section of %s does not say %q", epicWMemoryTitle, epicWEngineDocPath, want)
		}
	}

	for _, banned := range []string{epicWUnsupportedClaimNAS, epicWUnsupportedClaimFlat, "The cause is not known yet", "nothing in this document quotes"} {
		if strings.Contains(doc, banned) {
			t.Errorf("%s still says %q", epicWEngineDocPath, banned)
		}
	}
}

func TestTheReadmeDoesNotCallTheWholeRunBoundedInMemory_1706(t *testing.T) {
	readme := epicWRead(t, epicWReadmePath)

	for _, banned := range []string{"which is what makes it usable on a NAS", "so peak memory does not grow with entry count", "bounded in memory, which is what makes"} {
		if strings.Contains(readme, banned) {
			t.Errorf("%s still says %q", epicWReadmePath, banned)
		}
	}

	for _, want := range []string{"the walk on its own", epicWIdleMemoryBase + " plus " + epicWIdleMemoryPerEntry} {
		if !strings.Contains(strings.ToLower(readme), strings.ToLower(want)) {
			t.Errorf("%s does not say %q", epicWReadmePath, want)
		}
	}
}

func TestTheSpecStrikesTheOldMemoryLineAndDatesTheReplacement_1706(t *testing.T) {
	spec := epicWRead(t, epicWSpecPath)

	var line string

	for l := range strings.SplitSeq(spec, "\n") {
		if strings.HasPrefix(l, "- **W2.4 #1706") {
			line = l
		}
	}

	if line == "" {
		t.Fatalf("%s has no W2.4 #1706 line", epicWSpecPath)
	}

	for _, want := range []string{
		"~~Peak memory stays flat between a hundred thousand and a million entries (within 1.5x)~~",
		"2026-12-25",
		"failed",
		"1,000 MiB",
		"0.75 KiB",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the W2.4 #1706 line of %s does not say %q", epicWSpecPath, want)
		}
	}

	if !strings.Contains(spec, "- [x] The baselines are recorded from MERCURY and quoted in the wizard and in `docs/incremental-engine.md`.") {
		t.Errorf("%s does not tick the baselines line of the phase 2 exit gate, which the recorded run and the docs check prove", epicWSpecPath)
	}
}

func TestTheMatrixRowForTheBaselinesIsPassAndSaysWhatItDoesNotProve_1706(t *testing.T) {
	matrix := epicWRead(t, epicWMatrixPath)

	var row string

	for l := range strings.SplitSeq(matrix, "\n") {
		if strings.HasPrefix(l, "| W2.5 |") {
			row = l
		}
	}

	if row == "" {
		t.Fatalf("%s has no W2.5 row", epicWMatrixPath)
	}

	cells := strings.Split(row, " | ")
	if len(cells) < 5 || !strings.HasPrefix(strings.TrimSpace(cells[len(cells)-2]), "PASS") {
		t.Errorf("the W2.5 row of %s is not PASS: %s", epicWMatrixPath, row)
	}

	for _, want := range []string{"TestTheRecordedMemoryStaysInsideTheBudget_1706", "TestTheEngineDocQuotesNothingTheBaselineDocDoesNotHold", "NAS", "extrapolated"} {
		if !strings.Contains(row, want) {
			t.Errorf("the W2.5 row of %s does not mention %q", epicWMatrixPath, want)
		}
	}
}

func TestRetentionExpectationFollowsTheUTCDayTheRunsLandedOn_1706(t *testing.T) {
	at := func(day, hour, minute, second int) time.Time {
		return time.Date(2026, 12, day, hour, minute, second, 0, time.UTC)
	}

	run := func(started, completed time.Time) snapshotlifecycle.RunResult {
		return snapshotlifecycle.RunResult{StartedAt: started, CompletedAt: completed}
	}

	cases := []struct {
		name          string
		first, second snapshotlifecycle.RunResult
		deleted, kept int
		certain       bool
	}{
		{"two runs on one day delete the older", run(at(25, 10, 0, 0), at(25, 10, 1, 0)), run(at(25, 10, 2, 0), at(25, 10, 3, 0)), 1, 1, true},
		{"two runs either side of midnight UTC keep both", run(at(25, 23, 59, 0), at(25, 23, 59, 58)), run(at(26, 0, 0, 2), at(26, 0, 1, 0)), 0, 2, true},
		{"a second run that itself crosses midnight could land on either day", run(at(25, 23, 0, 0), at(25, 23, 1, 0)), run(at(25, 23, 59, 50), at(26, 0, 0, 10)), 0, 0, false},
		{"a first run that itself crosses midnight could land on either day", run(at(25, 23, 59, 50), at(26, 0, 0, 10)), run(at(26, 0, 5, 0), at(26, 0, 6, 0)), 0, 0, false},
		{"a local zone's date does not count, only the UTC one", run(at(25, 23, 30, 0).In(time.FixedZone("east", 10*3600)), at(25, 23, 31, 0).In(time.FixedZone("east", 10*3600))), run(at(25, 23, 40, 0), at(25, 23, 41, 0)), 1, 1, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deleted, kept, certain := epicWExpectedRetention(tc.first, tc.second)
			if certain != tc.certain {
				t.Fatalf("certain = %v, want %v", certain, tc.certain)
			}

			if certain && (deleted != tc.deleted || kept != tc.kept) {
				t.Errorf("expected deleted %d and kept %d, want %d and %d", deleted, kept, tc.deleted, tc.kept)
			}
		})
	}
}

func TestTheWizardSentenceQuotesTheMediansTheRecordsHold_1706(t *testing.T) {
	path := epicWRecordsDir + "records-wide-1m.jsonl"

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("the recorded run is not in the repository: %v", err)
	}
	defer f.Close()

	var first, steady, peaks []float64

	var files, sourceBytes, fileBytes int64

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)

	for scanner.Scan() {
		var rec epicWTimedRecord
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		for _, p := range rec.Phases {
			switch p.Name {
			case "first_run":
				first = append(first, p.Seconds)
			case "steady_run":
				steady = append(steady, p.Seconds)
			}
		}

		peaks = append(peaks, float64(rec.PeakRSSBytes))
		files, sourceBytes, fileBytes = rec.FirstRun.Files, rec.FirstRun.SourceBytesRead, rec.FileBytes
	}

	median := func(values []float64) float64 {
		slices.Sort(values)

		return values[len(values)/2]
	}

	wizard := epicWRead(t, "../../../ui/shared/src/pages/incrementalCost.ts")

	for _, want := range []string{
		fmt.Sprintf("firstRun: \"about %.0f seconds\"", median(first)),
		fmt.Sprintf("laterRun: \"about %.0f seconds\"", median(steady)),
		fmt.Sprintf("peakMemory: \"about %.0f MiB\"", median(peaks)/epicWBytesPerMiB),
		fmt.Sprintf("sourceRead: \"%.0f GB\"", float64(sourceBytes)/1e9),
		fmt.Sprintf("tree: \"%s files of %d KiB each\"", groupedDigits(files), fileBytes/1024),
	} {
		if !strings.Contains(wizard, want) {
			t.Errorf("the wizard's baseline does not say %s, which is what the wide-1m records hold", want)
		}
	}
}

func groupedDigits(n int64) string {
	digits := fmt.Sprint(n)

	var out []byte

	for i := range len(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out = append(out, ',')
		}

		out = append(out, digits[i])
	}

	return string(out)
}
