package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWriteAtomicNeverWritesThroughALinkAtTheOldTempName(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("root only"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "backup.dump.manifest.json")
	if err := os.Symlink(victim, target+".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(target, []byte("manifest"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "root only" {
		t.Fatalf("the file behind the link now reads %q", got)
	}
	if got, _ := os.ReadFile(target); string(got) != "manifest" {
		t.Fatalf("the target reads %q", got)
	}
	info, _ := os.Stat(target)
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v, want 0644", info.Mode().Perm())
	}
}

func TestWriteAtomicLeavesNothingBehindWhenItFails(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "x.json")
	if err := os.MkdirAll(filepath.Join(target, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(target, []byte("a"), 0o600); err == nil {
		t.Fatal("renaming over a directory succeeded")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftovers after a failed write: %v", entries)
	}
}

func TestOpenNoFollowRefusesALinkWithASentenceAndOpensAHardLink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.WriteFile(real, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	_, err := OpenNoFollow(link, os.O_CREATE|os.O_RDWR, 0o600)
	if !errors.Is(err, ErrSymlink) || !strings.Contains(err.Error(), "symbolic link") || !strings.Contains(err.Error(), link) {
		t.Fatalf("opening a link = %v, want ErrSymlink naming it", err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "not-there"), dangling); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenNoFollow(dangling, os.O_CREATE|os.O_RDWR, 0o600); !errors.Is(err, ErrSymlink) {
		t.Fatalf("opening a dangling link = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "not-there")); err == nil {
		t.Fatal("a dangling link made the open create its target")
	}
	hard := filepath.Join(dir, "hard")
	if err := os.Link(real, hard); err != nil {
		t.Fatal(err)
	}
	f, err := OpenNoFollow(hard, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("a hard link must open: %v", err)
	}
	_ = f.Close()
}

func TestWriteNewRefusesALinkAndAnExistingFile(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.WriteFile(real, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteNew(link, []byte("x"), 0o600); err == nil {
		t.Fatal("wrote through a link")
	}
	if err := WriteNew(real, []byte("x"), 0o600); err == nil {
		t.Fatal("overwrote an existing file")
	}
	if got, _ := os.ReadFile(real); string(got) != "keep" {
		t.Fatalf("the file reads %q", got)
	}
	fresh := filepath.Join(dir, "fresh")
	if err := WriteNew(fresh, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLinkAllowsAnOrdinaryLinkedSetup(t *testing.T) {
	base := t.TempDir()
	otherDisk := filepath.Join(base, "otherdisk")
	if err := os.MkdirAll(otherDisk, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherDisk, "state.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(base, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(stateDir, "state.db")
	if err := os.Symlink(filepath.Join(otherDisk, "state.db"), db); err != nil {
		t.Fatal(err)
	}
	if err := CheckLink(db); err != nil {
		t.Fatalf("a link the running user made = %v", err)
	}
	whole := filepath.Join(base, "linked-folder")
	if err := os.Symlink(otherDisk, whole); err != nil {
		t.Fatal(err)
	}
	if err := CheckLink(filepath.Join(whole, "state.db")); err != nil {
		t.Fatalf("a state folder reached through a link in a parent = %v", err)
	}
	if err := CheckLink(filepath.Join(base, "missing", "state.db")); err != nil {
		t.Fatalf("a path that does not exist yet = %v", err)
	}
}

func TestWriteAtomicHonoursTheUmaskLikeAPlainWrite(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	target := filepath.Join(t.TempDir(), "m.json")
	if err := WriteAtomic(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(target)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("under umask 077 the file is %v, want 0600 as os.WriteFile gives", info.Mode().Perm())
	}
}

func TestTheSweepTouchesOnlyOurOwnTempNames(t *testing.T) {
	dir := t.TempDir()
	base := "db.dump.manifest.json"
	old := time.Now().Add(-time.Hour)
	mk := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mine := mk(base + ".123456.tmp")
	oldFixed := mk(base + ".tmp")
	people := mk(base + ".before-upgrade.tmp")
	other := mk("other.json.123456.tmp")
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("v"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, base+".777.tmp")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(filepath.Join(dir, base), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{mine, oldFixed} {
		if _, err := os.Lstat(gone); err == nil {
			t.Fatalf("%s was not swept", gone)
		}
	}
	for _, kept := range []string{people, other, victim, link} {
		if _, err := os.Lstat(kept); err != nil {
			t.Fatalf("%s was removed: %v", kept, err)
		}
	}
}

func TestResolveOwnLinkWritesAtTheTargetAndKeepsTheLink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "known_hosts")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "known_hosts")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	target, err := ResolveOwnLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(target, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
	if got, _ := os.ReadFile(real); string(got) != "new\n" {
		t.Fatalf("the target reads %q", got)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveOwnLink(dangling); !errors.Is(err, ErrSymlink) {
		t.Fatalf("a dangling link = %v, want ErrSymlink with a sentence", err)
	}
}
