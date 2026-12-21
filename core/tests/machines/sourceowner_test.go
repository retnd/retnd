package machines

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheSourceAccountCanReadAndDeleteWhatATestSeedsUnderTheUploadDir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("a root test process owns what it seeds as root, which no unprivileged source account can match")
	}
	f := Start(t).Source(t)

	private := filepath.Join(f.UploadDir, "seeded", "private")
	must(t, os.MkdirAll(private, 0o750), "seed the private directory")
	must(t, os.WriteFile(filepath.Join(private, "object.bin"), []byte("payload"), 0o600), "seed the private file")

	shared := filepath.Join(f.UploadDir, "seeded", "shared")
	must(t, os.MkdirAll(shared, 0o755), "seed the shared directory")
	must(t, os.WriteFile(filepath.Join(shared, "to-delete.txt"), []byte("bye"), 0o644), "seed the shared file")

	uid := strings.TrimSpace(f.Inside(t, "id", "-u", User))
	home := "/home/" + User + "/upload/seeded"
	script := "cat " + home + "/private/object.bin >/dev/null && rm " + home + "/private/object.bin && rm " + home + "/shared/to-delete.txt"
	if _, errOut, err := dockerRun(dockerExecTimeout, "exec", "--user", uid, f.ContainerID(), "sh", "-c", script); err != nil {
		t.Fatalf("the source account (uid %s) could not read and delete what this test (uid %d) seeded: %v\n%s", uid, os.Getuid(), err, errOut)
	}
	for _, left := range []string{filepath.Join(private, "object.bin"), filepath.Join(shared, "to-delete.txt")} {
		if _, err := os.Stat(left); err == nil {
			t.Errorf("%s is still on the host after the source account deleted it", left)
		}
	}
}
