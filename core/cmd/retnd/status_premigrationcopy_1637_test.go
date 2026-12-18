package main

import (
	"slices"
	"testing"
)

func TestPreMigrationCopyLines_1637(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		problem string
		want    []string
	}{
		{"no migration ran", "", "", nil},
		{"kept", "/state/pre-migration-20261218T010203Z-schema22", "", []string{
			"pre-migration copy of the journal: kept at /state/pre-migration-20261218T010203Z-schema22",
		}},
		{"not kept", "", "not enough free space beside the journal", []string{
			"pre-migration copy of the journal: not kept, not enough free space beside the journal",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := preMigrationCopyLines(c.path, c.problem); !slices.Equal(got, c.want) {
				t.Errorf("preMigrationCopyLines(%q, %q) = %q, want %q", c.path, c.problem, got, c.want)
			}
		})
	}
}
