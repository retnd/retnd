//go:build linux

package safefile

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWriteOwnLinkedAsRootFallsBackInPlaceWhenTheFileIsABindMount(t *testing.T) {
	base := rootFolder(t)
	path := filepath.Join(base, "known_hosts")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount(path, path, "", unix.MS_BIND, ""); err != nil {
		t.Skipf("cannot bind mount here: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount(path, 0) })
	if err := WriteOwnLinked(path, []byte("new\n"), 0o600); err != nil {
		t.Fatalf("a bind-mounted known_hosts: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "new\n" {
		t.Fatalf("the file reads %q", got)
	}
}
