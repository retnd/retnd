package compat

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const epicVMatrixPath = "../../../docs/conformance/epic-v-matrix.md"

var epicVRowID = regexp.MustCompile(`^(V-\d\d|V[12]\.\d+|VV\.\d+)$`)

var emptyFalsification = regexp.MustCompile(`(?i)^(\W*|n/?a|none|nothing|tbd|todo|same)\W*$`)

type epicVLine struct {
	index int
	cols  []string
	fcol  int
	width int
}

func epicVLines(md string) []epicVLine {
	var out []epicVLine
	fcol, width := -1, 0
	for i, line := range strings.Split(md, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "|") {
			fcol, width = -1, 0
			continue
		}
		cols := splitRow(line)
		for j, c := range cols {
			if c == "Falsification" {
				fcol, width = j, len(cols)
			}
		}
		if epicVRowID.MatchString(cols[0]) {
			out = append(out, epicVLine{index: i, cols: cols, fcol: fcol, width: width})
		}
	}
	return out
}

func readsByHand(cols []string) bool {
	for _, c := range cols[1:] {
		for _, word := range []string{"PASS", "PARTIAL", "BLOCKED", "BY HAND"} {
			if strings.HasPrefix(c, word) {
				return word == "BY HAND"
			}
		}
	}
	return false
}

func rowsWithoutAFalsification(md string) []string {
	var problems []string
	for _, l := range epicVLines(md) {
		id := l.cols[0]
		switch {
		case readsByHand(l.cols):
		case l.fcol < 0:
			problems = append(problems, id+": its table has no Falsification column")
		case len(l.cols) != l.width:
			problems = append(problems, id+": the row has "+strconv.Itoa(len(l.cols))+" cells and its table header has "+strconv.Itoa(l.width))
		case emptyFalsification.MatchString(l.cols[l.fcol]):
			problems = append(problems, id+": its Falsification cell says nothing")
		}
	}
	return problems
}

func withCells(md, id string, edits map[int]string, removeFalsification bool) (string, bool) {
	lines := strings.Split(md, "\n")
	for _, l := range epicVLines(md) {
		if l.cols[0] != id {
			continue
		}
		cols := append([]string(nil), l.cols...)
		for idx, v := range edits {
			cols[idx] = v
		}
		if removeFalsification {
			cols = append(cols[:l.fcol], cols[l.fcol+1:]...)
		}
		lines[l.index] = "| " + strings.Join(cols, " | ") + " |"
		return strings.Join(lines, "\n"), true
	}
	return md, false
}

func falsificationColumnOf(t *testing.T, md, id string) int {
	t.Helper()
	for _, l := range epicVLines(md) {
		if l.cols[0] == id {
			return l.fcol
		}
	}
	t.Fatalf("no row %s in the matrix", id)
	return -1
}

func TestEveryRowOfTheEpicVMatrixCarriesAFalsification_1517(t *testing.T) {
	raw, err := os.ReadFile(epicVMatrixPath)
	if err != nil {
		t.Fatal(err)
	}
	md := string(raw)
	if rows := epicVLines(md); len(rows) < 60 {
		t.Fatalf("read %d EPIC V rows from %s, which is too few to be the real matrix", len(rows), epicVMatrixPath)
	}
	if problems := rowsWithoutAFalsification(md); len(problems) > 0 {
		t.Fatalf("rows with no falsification:\n%s", strings.Join(problems, "\n"))
	}
}

func TestTheFalsificationCheckCanFail_1517(t *testing.T) {
	raw, err := os.ReadFile(epicVMatrixPath)
	if err != nil {
		t.Fatal(err)
	}
	md := string(raw)
	if problems := rowsWithoutAFalsification(md); len(problems) > 0 {
		t.Fatalf("the control, the matrix as it is, was refused: %v", problems)
	}

	cases := []struct {
		name   string
		id     string
		value  string
		remove bool
	}{
		{name: "detailed row, empty", id: "V-01", value: ""},
		{name: "detailed row, a dash", id: "V-02", value: "-"},
		{name: "detailed row, not applicable", id: "V-03", value: "n/a"},
		{name: "detailed row, cell removed", id: "V-04", remove: true},
		{name: "gate row, empty", id: "V1.1", value: ""},
		{name: "gate row, a dash", id: "V2.4", value: "-"},
		{name: "gate row, none", id: "V2.6", value: "None"},
		{name: "gate row, cell removed", id: "V2.8", remove: true},
		{name: "ledger row, empty", id: "VV.1", value: ""},
		{name: "ledger row, to do", id: "VV.2", value: "TBD"},
		{name: "ledger row, cell removed", id: "VV.3", remove: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edits := map[int]string{}
			if !tc.remove {
				edits[falsificationColumnOf(t, md, tc.id)] = tc.value
			}
			mutated, ok := withCells(md, tc.id, edits, tc.remove)
			if !ok {
				t.Fatalf("no row %s in the matrix to plant the violation in", tc.id)
			}
			problems := rowsWithoutAFalsification(mutated)
			if len(problems) != 1 || !strings.HasPrefix(problems[0], tc.id+":") {
				t.Fatalf("planted a missing falsification in %s and got %v", tc.id, problems)
			}
		})
	}

	t.Run("a BY HAND row is read by a person and needs none", func(t *testing.T) {
		edits := map[int]string{1: "BY HAND (2026-12-25, #1517)", falsificationColumnOf(t, md, "V-26"): "-"}
		mutated, ok := withCells(md, "V-26", edits, false)
		if !ok {
			t.Fatal("no row V-26 in the matrix")
		}
		if problems := rowsWithoutAFalsification(mutated); len(problems) != 0 {
			t.Fatalf("a BY HAND row was refused: %v", problems)
		}
	})

	t.Run("a table whose header names no falsification is refused rather than skipped", func(t *testing.T) {
		mutated := strings.Replace(md, "| Falsification |", "| Notes |", 1)
		if problems := rowsWithoutAFalsification(mutated); len(problems) == 0 {
			t.Fatal("a table with no Falsification column read clean")
		}
	})
}
