package agenttools

import (
	"slices"
	"testing"
)

func TestAnAgentMayNotMoveACopyAside_1639(t *testing.T) {
	row, ok := Lookup("retry_backup")
	if !ok {
		t.Fatal("there is no retry_backup tool")
	}
	if !slices.Contains(row.AgentMayNotSet, "move_copy_aside") {
		t.Errorf("retry_backup's AgentMayNotSet is %v, missing move_copy_aside", row.AgentMayNotSet)
	}
}

func TestTheAsideListIsAReadToolAndTheRemoveIsNone_1639(t *testing.T) {
	var list, remove *Row
	for _, r := range Rows() {
		switch r.Key() {
		case "GET /backup-sets/{source}/{set}/aside":
			list = &r
		case "DELETE /backup-sets/{source}/{set}/aside/{name}":
			remove = &r
		}
	}
	if list == nil || list.Tool == "" || list.Scope != ScopeRead {
		t.Errorf("the aside list row is %+v, want a read-scope tool", list)
	}
	if list != nil {
		for _, f := range []string{"files[].name", "files[].path"} {
			if !slices.Contains(list.Untrusted, f) {
				t.Errorf("the aside list's Untrusted is %v, missing %q", list.Untrusted, f)
			}
		}
	}
	if remove == nil || remove.Tool != "" || remove.Why == "" {
		t.Errorf("the aside remove row is %+v, want a row with no tool and a reason", remove)
	}
}
