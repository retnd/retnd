package privacygate_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/testenv"
)

func callsNamed(t *testing.T, root string, name string) map[string]int {
	t.Helper()
	found := map[string]int{}
	fset := token.NewFileSet()
	for _, top := range []string{"core", "apps"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if d.Name() == "node_modules" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.HasPrefix(rel, "core/tests/") {
				return nil
			}
			file, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Errorf("parsing %s: %v", rel, err)
				return nil
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
					found[rel]++
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func TestOnlyTheArtifactPipelineEverDeletesFromASource_1559(t *testing.T) {
	testenv.SkipIfCoreWithoutApps(t)
	root := repoRoot(t)
	allowed := map[string]map[string]bool{
		"DeleteRemote": {
			"core/internal/lifecycle/remotedelete.go":      true,
			"core/internal/app/pipeline.go":                true,
			"core/internal/transport/contract/contract.go": true,
		},
		"deleteRemoteOne": {
			"core/internal/app/pipeline.go": true,
		},
	}
	for name, files := range allowed {
		found := callsNamed(t, root, name)
		var paths []string
		for p := range found {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			if !files[p] {
				t.Errorf("%s calls %s, and only the artifact pipeline (core/internal/app/pipeline.go, through core/internal/lifecycle/remotedelete.go) may delete from a source", p, name)
			}
		}
		for p := range files {
			if found[p] == 0 {
				t.Errorf("%s no longer calls %s, so this test no longer reads the code it describes", p, name)
			}
		}
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filepath.Join(root, "core/internal/app/cycle.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	checked := false
	ast.Inspect(file, func(n ast.Node) bool {
		stmt, ok := n.(*ast.IfStmt)
		if !ok {
			return true
		}
		cond, ok := stmt.Cond.(*ast.BinaryExpr)
		if !ok || cond.Op != token.EQL {
			return true
		}
		right, ok := cond.Y.(*ast.SelectorExpr)
		if !ok || right.Sel.Name != "EngineKopia" {
			return true
		}
		checked = true
		last := stmt.Body.List[len(stmt.Body.List)-1]
		if _, returns := last.(*ast.ReturnStmt); !returns {
			t.Errorf("core/internal/app/cycle.go: the branch for an incremental set no longer ends in a return, so its set could fall through to the artifact pipeline that deletes from a source")
		}
		return true
	})
	if !checked {
		t.Error("core/internal/app/cycle.go has no branch on model.EngineKopia any more, so this test no longer reads the code it describes")
	}
}
