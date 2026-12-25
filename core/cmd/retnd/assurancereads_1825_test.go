package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestIssue1825_TheReadsCommandSaysItsCountsAreItsOwnAndNotTheDaemons(t *testing.T) {
	out := captureStdout(t, func() { printAssuranceReads(service.AssuranceReads{}) })

	if !strings.Contains(out, "this command's own") || !strings.Contains(out, "/api/v1/assurance/reads") {
		t.Errorf("the output does not say the counts belong to this process and where the daemon's are:\n%s", out)
	}
}

func TestIssue1825_TheReadsJSONKeepsASpentBudgetAsZeroLeftAndNoBudgetAsNull(t *testing.T) {
	spent := int64(0)
	raw, err := json.Marshal(assuranceReadsWire(service.AssuranceReads{ReadBudgetPerDay: 100, ReadBudgetRemaining: &spent}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\"read_budget_remaining_bytes\":0") {
		t.Errorf("%s leaves out the spent budget", raw)
	}
	raw, _ = json.Marshal(assuranceReadsWire(service.AssuranceReads{}))
	if !strings.Contains(string(raw), "\"read_budget_remaining_bytes\":null") {
		t.Errorf("%s does not say null for a remaining budget when there is no budget", raw)
	}
}
