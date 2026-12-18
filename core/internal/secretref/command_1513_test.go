package secretref_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/secretref"
)

func resolverStub1513(t *testing.T, mode string) (secretref.Ref, string) {
	t.Helper()
	stub, err := filepath.Abs(filepath.Join("..", "keycustody", "testdata", "resolver.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	key := filepath.Join(dir, "identity.txt")
	if err := os.WriteFile(key, []byte("retnd-fixture-secret-1513\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return secretref.Ref{Command: []string{stub, mode, filepath.Join(dir, "runs"), key}}, stub
}

func TestATimeoutIsUnresolvableNeverWeaker_1513(t *testing.T) {
	defer secretref.SetCommandTimeout(300 * time.Millisecond)()
	ref, _ := resolverStub1513(t, "sleep")
	started := time.Now()
	secret, err := secretref.Resolve(context.Background(), ref)
	if err == nil {
		t.Fatalf("a command that printed a key and then outlived its timeout resolved to %d bytes", len(secret.Reveal()))
	}
	if secret.Reveal() != "" {
		t.Fatal("a timed-out command handed back material")
	}
	if !strings.Contains(err.Error(), "timeout") {
		t.Errorf("the refusal does not say the command timed out: %q", err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("the timeout took %s to fire", took)
	}
}

func TestANonZeroExitIsUnresolvableNeverWeaker_1513(t *testing.T) {
	ref, _ := resolverStub1513(t, "fail")
	secret, err := secretref.Resolve(context.Background(), ref)
	if err == nil || secret.Reveal() != "" {
		t.Fatalf("a command that exits 1 resolved (err %v)", err)
	}
}

func TestACommandErrorKeepsTodaysTextAndBriefDropsStderr_1513(t *testing.T) {
	ref, stub := resolverStub1513(t, "fail")
	_, err := secretref.Resolve(context.Background(), ref)
	if err == nil {
		t.Fatal("a command that exits 1 resolved")
	}
	stderr := "RETND-STDERR-CANARY-1513 the resolver could not reach its secrets manager\n"
	want := "secretref: command " + stub + ": exit status 1 (stderr: " + stderr + ")"
	if err.Error() != want {
		t.Fatalf("the error text changed:\n got %q\nwant %q", err.Error(), want)
	}
	var ce *secretref.CommandError
	if !errors.As(err, &ce) || ce.Executable != stub || ce.Stderr != stderr {
		t.Fatalf("errors.As(*CommandError) = %+v, want the executable and its stderr", ce)
	}

	brief := secretref.Brief(err)
	wantBrief := "secretref: command " + stub + ": exit status 1 (its stderr is shown by retnd encryption provider test)"
	if brief.Error() != wantBrief {
		t.Fatalf("Brief:\n got %q\nwant %q", brief.Error(), wantBrief)
	}
	if !errors.As(brief, &ce) {
		t.Error("Brief cut the chain: errors.As no longer finds the command error")
	}
	wrapped := errors.Join(errors.New("outer"), err)
	if b := secretref.Brief(wrapped).Error(); strings.Contains(b, "RETND-STDERR-CANARY-1513") || !strings.Contains(b, "outer") {
		t.Fatalf("Brief over a wrapped command error = %q, want the outer text and no stderr", b)
	}
	if secretref.Brief(nil) != nil {
		t.Error("Brief(nil) is not nil")
	}
	plain := errors.New("secretref: environment variable X is not set")
	if secretref.Brief(plain).Error() != plain.Error() {
		t.Error("Brief changed an error that has no command in it")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("RETND-STDERR-CANARY-1513")) {
		t.Fatal("control: the full error lost the stderr provider test shows")
	}
}
