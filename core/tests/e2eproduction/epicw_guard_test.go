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

var epicWMeasurementImports = map[string]bool{
	"time":            true,
	"runtime/metrics": true,
}

var epicWMeasurementNames = map[string]bool{
	"newHeapSampler": true, "peakRSSBytes": true, "Getrusage": true, "ReadMemStats": true,
}

func epicWMeasurementUses(name string, src any) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return nil, err
	}

	var uses []string

	for _, spec := range file.Imports {
		if path := strings.Trim(spec.Path.Value, "\""); epicWMeasurementImports[path] {
			uses = append(uses, "imports "+path)
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			if epicWMeasurementNames[node.Sel.Name] {
				uses = append(uses, "reaches "+node.Sel.Name)
			}
		case *ast.Ident:
			if epicWMeasurementNames[node.Name] {
				uses = append(uses, "reaches "+node.Name)
			}
		}

		return true
	})

	return uses, nil
}

func TestTheEpicWSmokeModeTimesNothing(t *testing.T) {
	for _, name := range epicWSmokeFiles {
		uses, err := epicWMeasurementUses(name, nil)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}

		for _, use := range uses {
			t.Errorf("%s %s; the smoke mode asserts correctness and times nothing, and measurement belongs in epicw_measure_full_test.go", name, use)
		}
	}
}

func TestTheEpicWGuardCatchesEveryWayToMeasure(t *testing.T) {
	for name, src := range map[string]string{
		"the clock":           "package p\nimport \"time\"\nvar _ = time.Now\n",
		"an aliased clock":    "package p\nimport clock \"time\"\nvar _ = clock.Now\n",
		"a heap read":         "package p\nimport \"runtime\"\nfunc f() { var m runtime.MemStats; runtime.ReadMemStats(&m) }\n",
		"the runtime metrics": "package p\nimport \"runtime/metrics\"\nvar _ = metrics.Read\n",
		"the resident size":   "package p\nimport \"syscall\"\nvar _ = syscall.Getrusage\n",
		"the heap sampler":    "package p\nvar _ = newHeapSampler\n",
		"the peak resident":   "package p\nvar _ = peakRSSBytes\n",
	} {
		uses, err := epicWMeasurementUses("probe.go", src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if len(uses) == 0 {
			t.Errorf("the guard lets %s through a smoke file", name)
		}
	}

	uses, err := epicWMeasurementUses("probe.go", "package p\nimport \"testing\"\nfunc f(t *testing.T) { t.Helper() }\n")
	if err != nil || len(uses) != 0 {
		t.Errorf("the guard flags a file that measures nothing: %v %v", uses, err)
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
