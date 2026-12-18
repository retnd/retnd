package packaging

import (
	"os"
	"strings"
	"testing"
)

func TestTheReleaseCandidatesAreDocumentedOnTheOfflinePath_1586(t *testing.T) {
	read := func(path string) string {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return string(raw)
	}
	branch := read("../../docs/release-branch.md")
	install := read("../../docs/install.md")
	deployment := read("../../docs/deployment.md")

	start := strings.Index(branch, "### Release candidates")
	if start < 0 {
		t.Fatal("docs/release-branch.md has no \"Release candidates\" subsection")
	}
	section := branch[start:]
	if end := strings.Index(section[3:], "\n### "); end >= 0 {
		section = section[:end+3]
	}

	for _, want := range []string{
		"--image-archive",
		"--mode upgrade",
		"-rc.N",
		"--build-arg VERSION=",
		"~/workspace/",
		"install.md#taking-a-release-candidate-onto-a-host",
		"install.md#taking-the-archive-by-hand",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the Release candidates subsection never says %q", want)
		}
	}

	for _, heading := range []string{"### Taking a release candidate onto a host", "### Taking the archive by hand"} {
		if !strings.Contains(install, heading) {
			t.Errorf("docs/install.md has no %q, which the subsection links to", heading)
		}
	}

	if !strings.Contains(deployment, "release-branch.md#release-candidates") {
		t.Error("docs/deployment.md does not point at the Release candidates subsection")
	}
}
