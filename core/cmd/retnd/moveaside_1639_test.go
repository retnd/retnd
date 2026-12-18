package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/lifecycle"
)

func mismatched1639(t *testing.T) deadEnd662 {
	t.Helper()
	fx := stage662DeadEnd(t, true)
	fx.drive662ToFailed(t)
	remote := filepath.Join(filepath.Dir(filepath.Dir(fx.final)), "remote", filepath.Base(fx.final))
	if err := os.WriteFile(remote, []byte("the host rewrote this object after the copy was made"), 0o644); err != nil {
		t.Fatal(err)
	}
	return fx
}

func asideOf1639(t *testing.T, fx deadEnd662) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(fx.final), ".aside"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestRetryMovesTheCopyAsideOnlyWithTheFlag_1639(t *testing.T) {
	fx := mismatched1639(t)
	code, out, _ := runCLI662(t, "retry", "--config", fx.configPath, fx.artifact.String())
	if code != exitFailure || !strings.Contains(out, "RETRY_OWN_COPY_MISMATCH") || !strings.Contains(out, "--move-copy-aside") {
		t.Fatalf("retry without the flag = %d %q, want exit %d, the refusal and the flag that gets past it", code, out, exitFailure)
	}
	if names := asideOf1639(t, fx); len(names) != 0 {
		t.Fatalf("a retry without the flag moved %v aside", names)
	}

	code, out, errOut := runCLI662(t, "retry", "--move-copy-aside", "--config", fx.configPath, fx.artifact.String())
	if code != exitOK {
		t.Fatalf("retry --move-copy-aside = %d, stdout %q, stderr %q", code, out, errOut)
	}
	names := asideOf1639(t, fx)
	if len(names) != 1 || !strings.HasPrefix(names[0], filepath.Base(fx.final)+".") {
		t.Fatalf(".aside holds %v, want the moved copy", names)
	}
	if !strings.Contains(out, filepath.Join(filepath.Dir(fx.final), ".aside", names[0])) {
		t.Errorf("the output does not say where the copy went: %q", out)
	}
	if got := stateOf(t, fx.configPath, fx.artifact); got != string(lifecycle.Discovered) {
		t.Errorf("the artifact is %s after the move, want DISCOVERED", got)
	}
}

func TestTheAsideVerbsListAndRemoveOnlyWithTheAcknowledgement_1639(t *testing.T) {
	fx := mismatched1639(t)
	if code, out, errOut := runCLI662(t, "retry", "--move-copy-aside", "--config", fx.configPath, fx.artifact.String()); code != exitOK {
		t.Fatalf("retry --move-copy-aside = %d %q %q", code, out, errOut)
	}
	names := asideOf1639(t, fx)
	if len(names) != 1 {
		t.Fatalf(".aside holds %v", names)
	}
	moved := filepath.Join(filepath.Dir(fx.final), ".aside", names[0])

	for _, args := range [][]string{
		{"backups", "aside", "list", "--config", fx.configPath},
		{"backups", "aside", "list", "--set", "production/postgres-primary", "--config", fx.configPath},
	} {
		code, out, errOut := runCLI662(t, args...)
		if code != exitOK || !strings.Contains(out, "production/postgres-primary/"+names[0]) || !strings.Contains(out, moved) {
			t.Errorf("%v = %d %q %q, want the moved copy by id and path", args, code, out, errOut)
		}
	}

	id := "production/postgres-primary/" + names[0]
	if code, _, _ := runCLI662(t, "backups", "aside", "remove", id, "--config", fx.configPath); code == exitOK {
		t.Error("remove without --acknowledge succeeded")
	}
	if _, err := os.Stat(moved); err != nil {
		t.Fatalf("remove without --acknowledge took the file: %v", err)
	}
	if code, out, errOut := runCLI662(t, "backups", "aside", "remove", id, "--acknowledge", "--config", fx.configPath); code != exitOK {
		t.Fatalf("remove --acknowledge = %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(moved); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s is still there after remove --acknowledge (%v)", moved, err)
	}
	if code, _, _ := runCLI662(t, "backups", "aside", "remove", id, "--acknowledge", "--config", fx.configPath); code == exitOK {
		t.Error("removing a name that is no longer aside succeeded")
	}
}

func TestTheAsideVerbsAreInTheUsage_1639(t *testing.T) {
	_, out, errOut := runCLI662(t)
	text := out + errOut
	for _, want := range []string{"backups aside list", "backups aside remove", "--move-copy-aside"} {
		if !strings.Contains(text, want) {
			t.Errorf("the usage text lacks %q", want)
		}
	}
}
