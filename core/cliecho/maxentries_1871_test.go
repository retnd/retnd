package cliecho

import (
	"strings"
	"testing"
)

func TestMaxEntriesIsEchoedOnCreateAndPatch_1871(t *testing.T) {
	create := strings.Replace(anIncrementalCreate, `"engine":"kopia"`, `"engine":"kopia","max_entries":500000`, 1)
	for _, tc := range []struct {
		action Action
		want   string
	}{
		{Action{Method: "POST", Route: "/backup-sets", Body: []byte(create)}, "--max-entries 500000"},
		{Action{Method: "PATCH", Route: "/backup-sets/{source}/{set}", Params: map[string]string{"source": "api-server", "set": "var-backups"}, Body: []byte(`{"max_entries":0}`)}, "--max-entries 0"},
	} {
		if got := Echo(tc.action).Shell(); !strings.Contains(got, tc.want) {
			t.Errorf("%s %s does not echo %q:\n  %s", tc.action.Method, tc.action.Route, tc.want, got)
		}
	}
}
