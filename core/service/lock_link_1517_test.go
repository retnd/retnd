//go:build unix

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryLockFileRefusesALinkAndSaysSo_1517(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the link rules are root's: everyone else runs the same calls as before")
	}
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(string) error{
		"startup": func(p string) error {
			l, err := acquireStartupLock(p)
			if err == nil {
				_ = l.release()
			}
			return err
		},
		"journal": func(p string) error {
			l, err := acquireJournalLock(p, 1)
			if err == nil {
				_ = l.release()
			}
			return err
		},
		"serving": func(p string) error {
			l, err := acquireServingLock(p)
			if err == nil {
				_ = l.release()
			}
			return err
		},
	}
	for name, take := range cases {
		link := filepath.Join(dir, name+"-lock")
		if err := os.Symlink(victim, link); err != nil {
			t.Fatal(err)
		}
		err := take(link)
		if err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("%s lock through a link = %v, want a refusal that says it is a symbolic link", name, err)
		}
	}
	if got, _ := os.ReadFile(victim); string(got) != "keep" {
		t.Fatalf("the file behind the links reads %q", got)
	}
}

func TestLocksStillWorkWhenTheStateFolderIsReachedThroughALink_1517(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "otherdisk", "state")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(base, "state")
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	l, err := acquireStartupLock(filepath.Join(linked, "state.db.startup-lock"))
	if err != nil {
		t.Fatalf("the startup lock in a folder reached through a link: %v", err)
	}
	_ = l.release()
}
