package placement

import (
	"testing"

	"github.com/retnd/retnd/core/internal/state"
)

func TestARowOnTheDestinationMediumAtTheKeyIsWhatMakesTheKeyKnown_1707(t *testing.T) {
	mv := state.Move{DestinationMedium: "offsite", DestinationKey: "retnd/a/b/c.dump"}
	cases := []struct {
		name string
		rows []state.Placement
		want bool
	}{
		{"no rows", nil, false},
		{"active at the key", []state.Placement{{Medium: "offsite", Location: "retnd/a/b/c.dump", Status: state.PlacementActive}}, true},
		{"delete pending at the key", []state.Placement{{Medium: "offsite", Location: "retnd/a/b/c.dump", Status: state.PlacementDeletePending}}, true},
		{"gone at the key", []state.Placement{{Medium: "offsite", Location: "retnd/a/b/c.dump", Status: state.PlacementGone}}, false},
		{"another medium at the key", []state.Placement{{Medium: "annual", Location: "retnd/a/b/c.dump", Status: state.PlacementActive}}, false},
		{"another key on the medium", []state.Placement{{Medium: "offsite", Location: "retnd/a/b/other.dump", Status: state.PlacementActive}}, false},
	}
	for _, c := range cases {
		if got := journalKnowsKey(state.Record{Placements: c.rows}, mv); got != c.want {
			t.Errorf("%s: journalKnowsKey = %v, want %v", c.name, got, c.want)
		}
	}
}
