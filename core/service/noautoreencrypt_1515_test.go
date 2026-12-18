package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var reencryptAllowedFiles = []string{
	"cmd/retnd/encryption.go",
	"cmd/retnd/encryptionroute.go",
	"service/reencrypt.go",
	"tests/movecrash/harness/main.go",
}

func reencryptStartsIn(fset *token.FileSet, file *ast.File) []string {
	var hits []string
	at := func(p token.Pos, what string) {
		hits = append(hits, fset.Position(p).String()+": "+what)
	}
	notFalse := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return !ok || id.Name != "false"
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if x.Sel.Name == "StartReencrypt" || x.Sel.Name == "RunReencrypt" {
				at(x.Sel.Pos(), x.Sel.Name)
			}
		case *ast.KeyValueExpr:
			if k, ok := x.Key.(*ast.Ident); ok && k.Name == "Reencrypt" && notFalse(x.Value) {
				at(k.Pos(), "Reencrypt: set in a literal")
			}
		case *ast.AssignStmt:
			for i, l := range x.Lhs {
				if sel, ok := l.(*ast.SelectorExpr); ok && sel.Sel.Name == "Reencrypt" && i < len(x.Rhs) && notFalse(x.Rhs[i]) {
					at(sel.Sel.Pos(), ".Reencrypt assigned")
				}
			}
		}
		return true
	})
	return hits
}

func TestNothingStartsAReencryptionOnItsOwn_1515(t *testing.T) {
	coreRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for _, f := range reencryptAllowedFiles {
		allowed[f] = true
	}
	hitsByFile := map[string][]string{}
	err = filepath.WalkDir(coreRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("parsing %s: %v", path, err)
			return nil
		}
		if hits := reencryptStartsIn(fset, file); len(hits) > 0 {
			rel, _ := filepath.Rel(coreRoot, path)
			hitsByFile[filepath.ToSlash(rel)] = hits
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var stray []string
	for rel, hits := range hitsByFile {
		if !allowed[rel] {
			stray = append(stray, rel+":\n    "+strings.Join(hits, "\n    "))
		}
	}
	sort.Strings(stray)
	if len(stray) > 0 {
		t.Errorf("a re-encryption can start from code that is not the reencrypt verb or its route (a rotation, a supersede, a scheduler tick and a health state never start one):\n%s", strings.Join(stray, "\n"))
	}
	for _, rel := range reencryptAllowedFiles {
		if len(hitsByFile[rel]) == 0 {
			t.Errorf("%s is on the allow-list and starts nothing, so the list is stale", rel)
		}
	}
}

func TestTheReencryptionGuardSeesWhatItClaimsToSee_1515(t *testing.T) {
	cases := []struct {
		name, src string
		want      int
	}{
		{"a rotation that starts one", "package p\nfunc f() { b.StartReencrypt(ctx, req) }", 1},
		{"a scheduler tick that runs one", "package p\nfunc f() { _, _ = b.RunReencrypt(ctx, req) }", 1},
		{"a plan literal that sets it", "package p\nvar p = placement.Plan{Reencrypt: true}", 1},
		{"a plan literal that sets it from a variable", "package p\nvar p = placement.Plan{Reencrypt: on}", 1},
		{"an assignment that sets it", "package p\nfunc f() { p.Reencrypt = true }", 1},
		{"a method value that defers it", "package p\nfunc f() { start := b.StartReencrypt; start(ctx, req) }", 1},
		{"a plan literal that clears it", "package p\nvar p = placement.Plan{Reencrypt: false}", 0},
		{"a comment that names it", "package p\n// b.StartReencrypt(ctx, req) is the verb\nfunc f() {}", 0},
		{"a declaration of it", "package p\nfunc (b *B) StartReencrypt(ctx context.Context) {}", 0},
	}
	for _, c := range cases {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "x.go", c.src, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := len(reencryptStartsIn(fset, file)); got != c.want {
			t.Errorf("%s: %d hits, want %d", c.name, got, c.want)
		}
	}
}
