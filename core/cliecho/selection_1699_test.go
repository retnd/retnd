package cliecho

import (
	"strings"
	"testing"
)

// Issue #1699: switching how a chain counts, alone, echoes --selection on
// both retention writes. With a chain it lives inside the --policy-file
// block like every other retention key, so it is not echoed beside it.

func TestSelection1699_ASettingsPatchOfOnlyTheSelectionEchoesTheFlag(t *testing.T) {
	line := Echo(Action{Method: "PATCH", Route: "/settings", Body: []byte(`{"retention":{"selection":"additional"}}`)})
	if line.Gap != "" {
		t.Fatalf("a selection-only patch prints a gap: %s", line.GapDetail)
	}
	if got, want := line.Shell(), Binary+" settings patch --selection additional"; got != want {
		t.Errorf("got\n  %s\nwant\n  %s", got, want)
	}
}

func TestSelection1699_AWholeChainKeepsTheSelectionInsideThePolicyFile(t *testing.T) {
	line := Echo(Action{Method: "PUT", Route: "/backup-sets/{source}/{set}/retention",
		Params: map[string]string{"source": "api-server", "set": "var-backups"},
		Body:   []byte(`{"selection":"additional","tiers":[{"name":"daily","granularity":"day","keep":7}]}`)})
	if strings.Contains(line.Shell(), "--selection") {
		t.Errorf("a chain with a selection echoes --selection beside --policy-file, which already carries it: %s", line.Shell())
	}
	if !strings.Contains(line.Shell(), "--policy-file") {
		t.Errorf("a whole chain does not echo --policy-file: %s", line.Shell())
	}
}
