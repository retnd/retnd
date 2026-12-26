//go:build unix

package local

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStore_AsRootEnrollNeverWritesThroughALinkAtTheOldTempName(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the link rules are root's: everyone else runs the same calls as before")
	}
	dir := t.TempDir()
	victim := filepath.Join(dir, "rootonly")
	if err := os.WriteFile(victim, []byte("root only"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "auth.json")
	if err := os.Symlink(victim, path+".tmp"); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	record := AdminRecord{Username: "bm-admin", PasswordHash: "$argon2id$fake", CreatedAt: time.Now().UTC()}
	if err := store.Enroll(record, nil); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "root only" {
		t.Fatalf("the file behind the link now reads %q", got)
	}
	if admin, err := NewStore(path).Admin(); err != nil || admin == nil || admin.Username != "bm-admin" {
		t.Fatalf("the store did not persist: %v, %v", admin, err)
	}
}
