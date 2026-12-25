package webhost

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestIssue1825_ASpentReadBudgetIsReportedAsZeroLeftAndNotLeftOut(t *testing.T) {
	spent := int64(0)
	left := int64(7)
	cases := []struct {
		name      string
		remaining *int64
		want      string
	}{
		{"spent", &spent, "\"read_budget_remaining_bytes\":0"},
		{"some left", &left, "\"read_budget_remaining_bytes\":7"},
	}
	for _, c := range cases {
		raw, err := json.Marshal(toAssuranceReadsBody(service.AssuranceReads{ReadBudgetPerDay: 100, ReadBudgetRemaining: c.remaining}))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), c.want) {
			t.Errorf("%s: %s lacks %s", c.name, raw, c.want)
		}
	}
}

func TestIssue1825_NoBudgetLeavesTheRemainingFieldOut(t *testing.T) {
	raw, err := json.Marshal(toAssuranceReadsBody(service.AssuranceReads{}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "read_budget_remaining_bytes") {
		t.Errorf("%s names a remaining budget although there is none", raw)
	}
}
