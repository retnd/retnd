package e2eproduction_test

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	epicWDocPath  = "../../../docs/perf/epic-w-incremental.md"
	epicWGatePath = "../../../docs/perf/gate.json"

	epicWEngineDocPath    = "../../../docs/incremental-engine.md"
	epicWEngineCostHeader = "### What the default costs, measured"
)

var epicWMetrics = []string{
	"first full run",
	"steady-state run",
	"source bytes read",
	"repository bytes written",
	"peak resident memory",
	"full maintenance window",
	"retention apply",
	"restore throughput",
}

func TestTheEpicWBaselineDocQuotesTheRecordedMediansAndSaysTheMemoryCriterionIsNotMet(t *testing.T) {
	raw, err := os.ReadFile(epicWDocPath)
	if err != nil {
		t.Fatalf("reading %s: %v", epicWDocPath, err)
	}

	doc := string(raw)

	for _, metric := range epicWMetrics {
		found := false

		for line := range strings.SplitSeq(doc, "\n") {
			if !strings.HasPrefix(line, "|") {
				continue
			}

			cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(cells[0])), metric) {
				continue
			}

			found = true

			if len(cells) != 5 {
				t.Errorf("%s row for %q has %d cells; it has a metric, three workloads and a gated column", epicWDocPath, metric, len(cells))

				continue
			}

			for i, name := range epicWFullNames {
				got := strings.TrimSpace(cells[i+1])
				if !recordedCell.MatchString(got) {
					t.Errorf("%s says %q for %q on %s; a recorded cell is a median, with a range in brackets unless it is exact", epicWDocPath, got, metric, name)
				}
			}
		}

		if !found {
			t.Errorf("%s has no table row for %q", epicWDocPath, metric)
		}
	}
}

var recordedCell = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?( \([0-9]+(\.[0-9]+)? to [0-9]+(\.[0-9]+)?\))?$`)

func TestTheEpicWBaselineDocNamesTheMemoryCriterionAsNotMetAndGatesNothing(t *testing.T) {
	raw, err := os.ReadFile(epicWDocPath)
	if err != nil {
		t.Fatalf("reading %s: %v", epicWDocPath, err)
	}

	doc := strings.ToLower(string(raw))
	for _, want := range []string{"the memory criterion is not met", "memory grows with the number of files", "not gated"} {
		if !strings.Contains(doc, want) {
			t.Errorf("%s does not say %q", epicWDocPath, want)
		}
	}

	for _, banned := range []string{"criterion is met", "stays flat"} {
		if strings.Contains(doc, banned) {
			t.Errorf("%s says %q, and the recorded run does not support it", epicWDocPath, banned)
		}
	}
}

func TestTheEpicWBaselineDocCarriesTheExactQueueCommands(t *testing.T) {
	raw, err := os.ReadFile(epicWDocPath)
	if err != nil {
		t.Fatalf("reading %s: %v", epicWDocPath, err)
	}

	doc := string(raw)

	for _, want := range []string{
		"/Users/rom/workspace/bench-queue.sh status",
		"/Users/rom/workspace/bench-queue.sh dh retnd-w24-$W golang:1.27-bookworm sh -c",
		"-tags kopiabench",
		"/Users/rom/workspace/bench-queue.sh run retnd-w24-$W-push -- /Users/rom/workspace/dh.sh push mercury retnd-w24-$W",
		"/Users/rom/workspace/bench-queue.sh run retnd-w24-$W-clean -- /Users/rom/workspace/dh.sh clean mercury retnd-w24-$W",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("%s does not carry %q", epicWDocPath, want)
		}
	}

	for line := range strings.SplitSeq(doc, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "/Users/rom/workspace/dh.sh") {
			t.Errorf("%s has %q outside a queue turn; every command that touches MERCURY runs inside one", epicWDocPath, line)
		}
	}

	for _, name := range epicWFullNames {
		if !strings.Contains(doc, "| `"+name+"` |") {
			t.Errorf("%s has no column for the %s workload", epicWDocPath, name)
		}

		if !strings.Contains(doc, "`retnd-w24-"+name+"`") {
			t.Errorf("%s never names the retnd-w24-%s job", epicWDocPath, name)
		}
	}
}

func TestNothingIsGatedUntilItIsRecorded(t *testing.T) {
	raw, err := os.ReadFile(epicWGatePath)
	if err != nil {
		t.Fatalf("reading %s: %v", epicWGatePath, err)
	}

	if strings.Contains(string(raw), "epic_w") {
		t.Errorf("%s carries an epic_w entry; a metric is gated only after the owner's recorded run says it is stable", epicWGatePath)
	}
}

func TestTheEngineDocQuotesNothingTheBaselineDocDoesNotHold(t *testing.T) {
	rowsIn := func(path, from string) map[string][]string {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}

		text := string(raw)
		if from != "" {
			_, after, found := strings.Cut(text, from)
			if !found {
				t.Fatalf("%s has no %q section", path, from)
			}

			text, _, _ = strings.Cut(after, "\n#")
		}

		rows := map[string][]string{}

		for line := range strings.SplitSeq(text, "\n") {
			if !strings.HasPrefix(line, "|") {
				continue
			}

			cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
			for _, metric := range epicWMetrics {
				if len(cells) >= 4 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(cells[0])), metric) {
					rows[metric] = []string{strings.TrimSpace(cells[1]), strings.TrimSpace(cells[2]), strings.TrimSpace(cells[3])}
				}
			}
		}

		return rows
	}

	baseline := rowsIn(epicWDocPath, "")
	engine := rowsIn(epicWEngineDocPath, epicWEngineCostHeader)

	for _, metric := range epicWMetrics {
		want, ok := baseline[metric]
		if !ok {
			t.Errorf("%s has no row for %q", epicWDocPath, metric)

			continue
		}

		got, ok := engine[metric]
		if !ok {
			t.Errorf("%s has no row for %q under %q", epicWEngineDocPath, metric, epicWEngineCostHeader)

			continue
		}

		if !slices.Equal(got, want) {
			t.Errorf("%s says %q for %q where %s holds %q", epicWEngineDocPath, got, metric, epicWDocPath, want)
		}
	}
}
