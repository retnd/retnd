package keycustody_test

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/secretref"
)

const stderrCanary1513 = "RETND-STDERR-CANARY-1513"

func resolverStub1513(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("testdata", "resolver.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func identityFile1513(t *testing.T, suite copycrypt.Suite) (string, []byte) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	material, _, err := suite.Generate()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "identity.txt")
	if err := os.WriteFile(path, append(append([]byte(nil), material...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, bytes.TrimSpace(material)
}

func commandRef1513(t *testing.T, mode, keyPath string) (secretref.Ref, func() int) {
	t.Helper()
	counter := filepath.Join(t.TempDir(), "runs")
	ref := secretref.Ref{Command: []string{resolverStub1513(t), mode, counter, keyPath}}
	return ref, func() int {
		b, err := os.ReadFile(counter)
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Count(b, []byte("\n"))
	}
}

func TestACommandReferenceRunsOncePerSession_1513(t *testing.T) {
	key, material := identityFile1513(t, copycrypt.Default())
	ref, runs := commandRef1513(t, "ok", key)
	ctx, end := keycustody.WithResolutionSession(context.Background())

	for i := 0; i < 3; i++ {
		if p := keycustody.ProbeExternal(ctx, ref); p.State != keycustody.Resolves {
			t.Fatalf("probe %d = %v, want resolves", i, p)
		}
	}
	for i := 0; i < 2; i++ {
		if err := keycustody.WithExternalKey(ctx, ref, func(k []byte) error {
			if !bytes.Equal(k, material) {
				t.Errorf("call %d was handed something other than the identity the command printed", i)
			}
			return nil
		}); err != nil {
			t.Fatalf("WithExternalKey %d: %v", i, err)
		}
	}
	if got := runs(); got != 1 {
		t.Fatalf("the command ran %d times inside one session, want 1", got)
	}

	end()
	if p := keycustody.ProbeExternal(ctx, ref); p.State != keycustody.Resolves {
		t.Fatalf("probe after the session ended = %v", p)
	}
	if got := runs(); got != 2 {
		t.Fatalf("after the session ended the command ran %d times in all, want 2: a closed session must resolve again", got)
	}
}

func TestAFailedResolutionIsCachedForTheRestOfTheSession_1513(t *testing.T) {
	ref, runs := commandRef1513(t, "fail", "")
	ctx, end := keycustody.WithResolutionSession(context.Background())
	defer end()

	var errs []error
	for i := 0; i < 4; i++ {
		errs = append(errs, keycustody.WithExternalKey(ctx, ref, func([]byte) error {
			t.Error("the callback ran for a reference that does not resolve")
			return nil
		}))
	}
	if got := runs(); got != 1 {
		t.Fatalf("a failing command ran %d times inside one session, want 1", got)
	}
	for i, err := range errs {
		if err == nil {
			t.Fatalf("call %d succeeded", i)
		}
	}
	if !strings.Contains(errs[1].Error(), "earlier in this run") {
		t.Errorf("a cached failure does not say it was resolved earlier in this run: %q", errs[1])
	}
}

func TestWithoutASessionEveryCallRunsTheCommand_1513(t *testing.T) {
	key, _ := identityFile1513(t, copycrypt.Default())
	ref, runs := commandRef1513(t, "ok", key)
	for i := 0; i < 3; i++ {
		if p := keycustody.ProbeExternal(context.Background(), ref); p.State != keycustody.Resolves {
			t.Fatalf("probe %d = %v", i, p)
		}
	}
	if got := runs(); got != 3 {
		t.Fatalf("with no session the command ran %d times for three probes, want 3", got)
	}
}

func TestAFileReferenceIsReadOnEveryCallInsideASession_1513(t *testing.T) {
	path, first := identityFile1513(t, copycrypt.Default())
	ref := secretref.Ref{File: path}
	ctx, end := keycustody.WithResolutionSession(context.Background())
	defer end()

	var got [][]byte
	read := func() {
		if err := keycustody.WithExternalKey(ctx, ref, func(k []byte) error {
			got = append(got, append([]byte(nil), k...))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	read()
	second, _, err := copycrypt.Default().Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(append([]byte(nil), second...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	read()
	if !bytes.Equal(got[0], first) || !bytes.Equal(got[1], bytes.TrimSpace(second)) {
		t.Fatal("a file reference was served from the session: the cache is for command references only")
	}
}

func TestTwoArgumentListsForOneExecutableAreTwoEntries_1513(t *testing.T) {
	key, _ := identityFile1513(t, copycrypt.Default())
	a, runsA := commandRef1513(t, "ok", key)
	b, runsB := commandRef1513(t, "ok", key)
	ctx, end := keycustody.WithResolutionSession(context.Background())
	defer end()
	for _, ref := range []secretref.Ref{a, b, a, b} {
		if p := keycustody.ProbeExternal(ctx, ref); p.State != keycustody.Resolves {
			t.Fatalf("probe = %v", p)
		}
	}
	if runsA() != 1 || runsB() != 1 {
		t.Fatalf("runs %d and %d, want one each: the entry is the whole reference, arguments included", runsA(), runsB())
	}
}

func TestACallbackThatZeroesItsKeyLeavesTheSessionsCopyAlone_1513(t *testing.T) {
	key, material := identityFile1513(t, copycrypt.Default())
	ref, _ := commandRef1513(t, "ok", key)
	ctx, end := keycustody.WithResolutionSession(context.Background())
	defer end()
	for i := 0; i < 2; i++ {
		if err := keycustody.WithExternalKey(ctx, ref, func(k []byte) error {
			if !bytes.Equal(k, material) {
				t.Errorf("call %d was handed a zeroed or changed key", i)
			}
			for j := range k {
				k[j] = 0
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnErrorLeavingWithExternalKeyCarriesNoStderr_1513(t *testing.T) {
	ref, _ := commandRef1513(t, "fail", "")
	err := keycustody.WithExternalKey(context.Background(), ref, func([]byte) error { return nil })
	if err == nil {
		t.Fatal("a failing command resolved")
	}
	if strings.Contains(err.Error(), stderrCanary1513) {
		t.Fatalf("the error leaving WithExternalKey carries the command's stderr: %q", err)
	}
	if !strings.Contains(err.Error(), "provider test") {
		t.Errorf("the brief error does not say where the stderr can be read: %q", err)
	}
	probe := keycustody.ProbeExternal(context.Background(), ref)
	if probe.State != keycustody.Unreachable || strings.Contains(probe.Reason, stderrCanary1513) {
		t.Fatalf("ProbeExternal = %+v, want unreachable with no stderr in the reason", probe)
	}
	diag := keycustody.DiagnoseExternal(context.Background(), ref)
	if diag.State != keycustody.Unreachable || !strings.Contains(diag.Reason, stderrCanary1513) {
		t.Fatalf("DiagnoseExternal = %+v, want unreachable with the command's stderr in the reason", diag)
	}
}

func TestDiagnoseWithholdsAKeyPrintedOnStderr_1513(t *testing.T) {
	for _, suite := range copycrypt.Suites() {
		t.Run(suite.ID(), func(t *testing.T) {
			key, material := identityFile1513(t, suite)
			ref, _ := commandRef1513(t, "keyonstderr", key)
			diag := keycustody.DiagnoseExternal(context.Background(), ref)
			if !strings.Contains(diag.Reason, stderrCanary1513) {
				t.Fatalf("control: the diagnosis lost the stderr it is meant to show: %q", diag.Reason)
			}
			if strings.Contains(diag.Reason, string(material)) {
				t.Fatalf("a %s identity printed on stderr reached the diagnosis", suite.ID())
			}
			if !strings.Contains(diag.Reason, "[a key was here and is withheld]") {
				t.Errorf("the diagnosis does not say a key was withheld: %q", diag.Reason)
			}
		})
	}
}

func TestNoResolutionSessionOutlivesItsOperation_1513(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	opened := map[string]bool{}
	var problems []string
	fset := token.NewFileSet()
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if fn.Name.Name == "WithResolutionSession" && fn.Recv == nil && f.Name.Name == "keycustody" {
				continue
			}
			name := f.Name.Name + "." + fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				typ := fn.Recv.List[0].Type
				if star, ok := typ.(*ast.StarExpr); ok {
					typ = star.X
				}
				if id, ok := typ.(*ast.Ident); ok {
					name = f.Name.Name + "." + id.Name + "." + fn.Name.Name
				}
			}
			calls, assigned := 0, 0
			var ends []string
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if isSessionOpen1513(x) {
						calls++
					}
				case *ast.AssignStmt:
					if len(x.Rhs) == 1 && len(x.Lhs) == 2 {
						if call, ok := x.Rhs[0].(*ast.CallExpr); ok && isSessionOpen1513(call) {
							if id, ok := x.Lhs[1].(*ast.Ident); ok && id.Name != "_" {
								if _, ok := x.Lhs[0].(*ast.Ident); ok {
									assigned++
									ends = append(ends, id.Name)
								}
							}
						}
					}
				}
				return true
			})
			if calls == 0 {
				continue
			}
			if calls != assigned {
				problems = append(problems, rel+": "+name+" opens a resolution session without binding its context and end function to local names")
				continue
			}
			for _, e := range ends {
				if !defersCall1513(fn.Body, e) {
					problems = append(problems, rel+": "+name+" opens a resolution session and does not defer "+e+"() in the same function")
				}
			}
			opened[name] = true
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	for _, want := range []string{
		"placement.Engine.RunCycle",
		"placement.Engine.EncryptExisting",
		"service.BackupService.PlanReencrypt",
		"service.BackupService.EncryptionCopies",
		"app.Service.Scrub",
		"app.Service.evaluateAlerts",
	} {
		if !opened[want] {
			problems = append(problems, want+" does not open a resolution session for its operation")
		}
	}
	sort.Strings(problems)
	for _, p := range problems {
		t.Error(p)
	}
}

func isSessionOpen1513(call *ast.CallExpr) bool {
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name == "WithResolutionSession"
	case *ast.Ident:
		return f.Name == "WithResolutionSession"
	}
	return false
}

func defersCall1513(body *ast.BlockStmt, name string) bool {
	for _, stmt := range body.List {
		d, ok := stmt.(*ast.DeferStmt)
		if !ok {
			continue
		}
		if id, ok := d.Call.Fun.(*ast.Ident); ok && id.Name == name && len(d.Call.Args) == 0 {
			return true
		}
	}
	return false
}
