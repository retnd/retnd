package e2eproduction_test

import (
	"os"
	"strings"
	"testing"
)

const (
	epicWDocPath  = "../../../docs/perf/epic-w-incremental.md"
	epicWGatePath = "../../../docs/perf/gate.json"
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

func TestTheEpicWBaselineDocSaysNothingIsMeasuredYet(t *testing.T) {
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
				if got := strings.TrimSpace(cells[i+1]); got != "not yet measured" {
					t.Errorf("%s says %q for %q on %s; nothing is measured yet", epicWDocPath, got, metric, name)
				}
			}
		}

		if !found {
			t.Errorf("%s has no table row for %q that says \"not yet measured\"", epicWDocPath, metric)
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
