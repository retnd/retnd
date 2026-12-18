package e2eproduction_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

var epicWSmokeFiles = []string{
	"epicw_workload_test.go",
	"epicw_run_test.go",
	"epicw_smoke_test.go",
	"epicw_measure_off_test.go",
}

var epicWClockCalls = map[string]bool{
	"Now": true, "Since": true, "Until": true, "Sleep": true, "After": true,
	"AfterFunc": true, "Tick": true, "NewTicker": true, "NewTimer": true,
}

var epicWMeasurementNames = map[string]bool{
	"newHeapSampler": true, "peakRSSBytes": true, "Getrusage": true,
}

func TestTheEpicWSmokeModeTimesNothing(t *testing.T) {
	for _, name := range epicWSmokeFiles {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}

		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := node.X.(*ast.Ident); ok && pkg.Name == "time" && epicWClockCalls[node.Sel.Name] {
					t.Errorf("%s reads the clock through time.%s; the smoke mode asserts correctness and times nothing", name, node.Sel.Name)
				}

				if epicWMeasurementNames[node.Sel.Name] {
					t.Errorf("%s reaches %s; measurement belongs in epicw_measure_full_test.go", name, node.Sel.Name)
				}
			case *ast.Ident:
				if epicWMeasurementNames[node.Name] {
					t.Errorf("%s reaches %s; measurement belongs in epicw_measure_full_test.go", name, node.Name)
				}
			}

			return true
		})
	}
}

func TestTheEpicWMeasurementIsBehindTheBenchTagAndTheSmokeIsNot(t *testing.T) {
	for file, tag := range map[string]string{
		"epicw_measure_full_test.go": "//go:build kopiabench",
		"epicw_measure_off_test.go":  "//go:build !kopiabench",
	} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("reading %s: %v", file, err)
		}

		if first, _, _ := strings.Cut(string(raw), "\n"); first != tag {
			t.Errorf("%s opens with %q; it has to open with %q", file, first, tag)
		}
	}
}
