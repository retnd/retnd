package dockerlease

import (
	"strings"
	"testing"
	"time"
)

func TestTheRunLabelIsTheRunIdTheGateHandsDown(t *testing.T) {
	if got := runIDFrom("e2e-core-machines-4242-1797700000", "mars", 7, time.Unix(1797700000, 0)); got != "e2e-core-machines-4242-1797700000" {
		t.Fatalf("runIDFrom with RETND_RUN_ID set = %q, want the id the gate handed down", got)
	}
}

func TestWithoutARunIdEveryProcessNamesItsOwnRun(t *testing.T) {
	at := time.Unix(1797700000, 0)
	one := runIDFrom("", "mars", 41, at)
	two := runIDFrom("", "mars", 42, at)
	if one == "" || one == two {
		t.Fatalf("two processes without RETND_RUN_ID got %q and %q, want two different, non-empty run ids", one, two)
	}
	if strings.ContainsAny(one, " =;/") {
		t.Fatalf("run id %q is not a plain label value", one)
	}
}

func TestARunIdThatIsNoLabelValueIsNotUsed(t *testing.T) {
	at := time.Unix(1797700000, 0)
	for _, odd := range []string{"a b", "x;rm -rf", "a=b", strings.Repeat("x", 200)} {
		got := runIDFrom(odd, "mars", 41, at)
		if got == odd || got != runIDFrom("", "mars", 41, at) {
			t.Errorf("runIDFrom(%q) = %q, want this process's own id instead", odd, got)
		}
	}
}

func TestRunSpecIsTheRunLabel(t *testing.T) {
	if !strings.HasPrefix(RunSpec, RunKey+"=") || len(RunSpec) <= len(RunKey)+1 {
		t.Fatalf("RunSpec = %q, want %s=<run id>", RunSpec, RunKey)
	}
	if RunKey != "retnd.run" {
		t.Fatalf("RunKey = %q, but ci-docker.sh, the shard runner and the sweep remove by retnd.run", RunKey)
	}
}
