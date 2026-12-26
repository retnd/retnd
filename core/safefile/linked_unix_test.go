//go:build unix

package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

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

func plant(t *testing.T, dir string) (victim, link string) {
	t.Helper()
	victim = filepath.Join(dir, "rootonly")
	if err := os.WriteFile(victim, []byte("root only\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link = filepath.Join(dir, "known_hosts")
	return victim, link
}

func TestWriteOwnLinkedWritesAtTheTargetAndKeepsTheLink(t *testing.T) {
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
	if err := WriteOwnLinked(link, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
	if got, _ := os.ReadFile(real); string(got) != "new\n" {
		t.Fatalf("the target reads %q", got)
	}
}

func TestWriteOwnLinkedWithoutALinkCreatesAndReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_hosts")
	for _, content := range []string{"one\n", "two\n"} {
		if err := WriteOwnLinked(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Fatalf("reads %q, want %q", got, content)
		}
	}
}

func TestWriteOwnLinkedRefusesADanglingLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), link); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("x"), 0o600); !errors.Is(err, ErrSymlink) {
		t.Fatalf("a dangling link = %v, want ErrSymlink", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "nowhere")); err == nil {
		t.Fatal("the target of a dangling link was created")
	}
}

func TestWriteOwnLinkedKeepsWorkingInAFolderTheUserCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(locked, "known_hosts")
	if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	link := filepath.Join(dir, "known_hosts")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(real); string(got) != "new\n" {
		t.Fatalf("the target reads %q", got)
	}
}

func TestWriteOwnLinkedRefusesAForeignLinkAsRootAndKeepsTheVictim(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to plant a link owned by another user")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	victim, link := plant(t, dir)
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(link, 1000, 1000); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("host key line\n"), 0o600); !errors.Is(err, ErrSymlink) {
		t.Fatalf("a link owned by another user = %v, want ErrSymlink", err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "root only\n" {
		t.Fatalf("the root-only file now reads %q", got)
	}
}

func TestWriteOwnLinkedRefusesAChainWithOneForeignLinkAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to plant a link owned by another user")
	}
	dir := t.TempDir()
	victim, link := plant(t, dir)
	middle := filepath.Join(dir, "middle")
	if err := os.Symlink(victim, middle); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(middle, 1000, 1000); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(middle, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("host key line\n"), 0o600); !errors.Is(err, ErrSymlink) {
		t.Fatalf("a chain through a foreign link = %v, want ErrSymlink", err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "root only\n" {
		t.Fatalf("the root-only file now reads %q", got)
	}
}

func TestWriteOwnLinkedRefusesATargetInAFolderOthersCanWriteAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	dir := t.TempDir()
	open := filepath.Join(dir, "open")
	if err := os.Mkdir(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(open, "known_hosts")
	if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "known_hosts")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("new\n"), 0o600); !errors.Is(err, ErrSymlink) {
		t.Fatalf("a target in a world-writable folder = %v, want ErrSymlink", err)
	}
	if got, _ := os.ReadFile(real); string(got) != "old\n" {
		t.Fatalf("the file reads %q", got)
	}
}

func TestWriteOwnLinkedFollowsLinksOwnedByTheRunningUserThroughAChain(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	middle := filepath.Join(dir, "middle")
	link := filepath.Join(dir, "known_hosts")
	if err := os.Symlink(real, middle); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("middle", link); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(real); string(got) != "new\n" {
		t.Fatalf("the target reads %q", got)
	}
}

func TestWriteOwnLinkedCreatesAFileBehindAFolderLink(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkedDir := filepath.Join(dir, "linked")
	if err := os.Symlink(realDir, linkedDir); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(filepath.Join(linkedDir, "known_hosts"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(realDir, "known_hosts")); string(got) != "new\n" {
		t.Fatalf("the file reads %q", got)
	}
}
