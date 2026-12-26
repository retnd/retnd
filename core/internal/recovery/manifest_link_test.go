package recovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteManifestDoesNotWriteThroughALinkAtTheOldTempName(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the link rules are root's: everyone else runs the same calls as before")
	}
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "root-only")
	if err := os.WriteFile(victim, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := testManifest()
	if err := os.Symlink(victim, ManifestPath(dir, m.ArtifactName)+".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "secret" {
		t.Fatalf("the file behind the link now reads %q", got)
	}
	if _, err := ReadManifest(ManifestPath(dir, m.ArtifactName)); err != nil {
		t.Fatalf("the manifest did not land: %v", err)
	}
}
