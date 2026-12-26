package keycustody_test

import (
	"strings"
	"testing"
)

func TestTheBundleInstructionsSayWhereTheSidecarIsAndWhatToDoWithoutIt_1559(t *testing.T) {
	s := openStore(t, t.TempDir())
	_, bundleBytes, _, _ := exportBundle(t, s)
	text := strings.Join(readBundle(t, bundleBytes).Instructions, "\n")
	if strings.Contains(text, "stored next to the copy") {
		t.Errorf("the bundle instructions put the sidecar next to the copy in the bucket, and nothing uploads it:\n%s", text)
	}
	for _, want := range []string{
		"beside the local copy",
		"not uploaded",
		"--digest",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the bundle instructions do not say %q:\n%s", want, text)
		}
	}
}
