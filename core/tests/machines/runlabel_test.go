package machines

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func TestEveryDockerCallThatLabelsItsWorkAlsoLabelsItsRun(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	sites := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			var items []ast.Expr
			switch n := node.(type) {
			case *ast.CallExpr:
				items = n.Args
			case *ast.CompositeLit:
				items = n.Elts
			default:
				return true
			}
			owner, run := false, false
			for _, item := range items {
				sel, ok := item.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "dockerlease" {
					owner = owner || sel.Sel.Name == "LabelSpec"
					run = run || sel.Sel.Name == "RunSpec"
				}
			}
			if owner {
				sites++
				if !run {
					t.Errorf("%s labels a container or network with dockerlease.LabelSpec but not dockerlease.RunSpec, so a killed run's leftover cannot be found by its run", fset.Position(node.Pos()))
				}
			}
			return true
		})
	}
	if sites < 6 {
		t.Fatalf("found %d docker calls labelled with dockerlease.LabelSpec, want at least the 6 this package makes", sites)
	}
}
