package webhost

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode"

	"github.com/retnd/retnd/core/service"
)

func serviceMethodsThatCanAnswerOperationAlreadyRunning(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("../../../core/service/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no core/service sources found (%v)", err)
	}
	fset := token.NewFileSet()
	out := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", f, err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Body == nil || !fn.Name.IsExported() {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.SelectorExpr:
					if x, ok := v.X.(*ast.SelectorExpr); ok && x.Sel.Name == "runOnce" && (v.Sel.Name == "TryLock" || v.Sel.Name == "Lock") {
						out[fn.Name.Name] = true
					}
				case *ast.Ident:
					if v.Name == "ErrOperationAlreadyRunning" {
						out[fn.Name.Name] = true
					}
				}
				return true
			})
		}
	}
	return out
}

func TestEveryEncryptionRouteWhoseServiceMethodTakesTheRunLockDeclaresOperationAlreadyRunning_1517(t *testing.T) {
	methods := serviceMethodsThatCanAnswerOperationAlreadyRunning(t)
	for _, name := range []string{"PatchEncryptionPolicy", "ResetEncryptionPolicy"} {
		if !methods[name] {
			t.Fatalf("the scan does not see %s take the run lock, so it proves nothing about the contract", name)
		}
	}
	endpoints := contractEndpoints()
	requests := map[string]string{}
	for _, tc := range everyEncryptionRequest {
		requests[tc.name] = tc.method + " " + tc.path + " " + tc.body
	}
	operationOf := map[string]string{
		"patch": "patchEncryptionPolicy", "reset": "resetEncryptionPolicy", "set": "setBackupSetEncryption",
		"clear": "clearBackupSetEncryption", "create": "createEncryptionKey", "rotate": "rotateEncryptionKey",
		"retire": "retireEncryptionKey", "confirm": "confirmRecoveryBundle", "verify": "startDecryptVerify",
	}
	var names []string
	for name := range operationOf {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		operation := operationOf[name]
		runes := []rune(operation)
		runes[0] = unicode.ToUpper(runes[0])
		if !methods[string(runes)] {
			continue
		}
		t.Run(operation, func(t *testing.T) {
			b := newEncryptionFakeBackend()
			b.err = service.ErrOperationAlreadyRunning
			router := encryptionRouter(b, alwaysPassGate{}, nil)
			var tc struct{ name, method, path, body string }
			for _, r := range everyEncryptionRequest {
				if r.name == name {
					tc = r
				}
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, validatorRequest(tc.method, tc.path, tc.body, ""))
			if rec.Code != http.StatusConflict || responseErrorCode(rec.Body.String()) != "OPERATION_ALREADY_RUNNING" {
				t.Fatalf("%s answered %d %s for a run in progress", operation, rec.Code, rec.Body.String())
			}
			declared := endpoints[operation].ErrorCodes[rec.Code]
			for _, c := range declared {
				if string(c) == "OPERATION_ALREADY_RUNNING" {
					return
				}
			}
			t.Errorf("%s can answer %d OPERATION_ALREADY_RUNNING, which api/v1/openapi.json does not list for it (it lists %v)", operation, rec.Code, declared)
		})
	}
}
