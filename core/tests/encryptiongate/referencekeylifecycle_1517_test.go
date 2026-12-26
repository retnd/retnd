package encryptiongate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var encryptionReferenceRow_1517 = regexp.MustCompile(`(?s)<tr><td><code>encryption</code></td>(.*?)</tr>`)

func TestTheSiteReferenceEncryptionRowNamesTheExternalKeyLifecycle_1517(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs/site/reference.html"))
	if err != nil {
		t.Fatalf("reading reference.html: %v", err)
	}
	row := encryptionReferenceRow_1517.FindStringSubmatch(string(raw))
	if row == nil {
		t.Fatal("docs/site/reference.html's command table has no `encryption` row to hold to the external key lifecycle")
	}
	for _, want := range []string{
		"key supersede",
		"policy patch --external-file P --keep-previous",
		"policy patch --forget-previous REFERENCE",
		"--from-local",
	} {
		if !strings.Contains(row[1], want) {
			t.Errorf("docs/site/reference.html's `encryption` row does not say %q", want)
		}
	}
}

func TestNoPageCallsAPerSetKeepPreviousTerminalOnly_1517(t *testing.T) {
	root := repoRoot(t)
	for _, rel := range []string{"docs/encrypted-copies.md", "docs/site/web-ui.html"} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("reading %s: %v", rel, err)
		}
		for _, stale := range []string{
			"keeping a reference on one set",
			"`--keep-previous` on a backup set's own provider",
		} {
			if strings.Contains(string(raw), stale) {
				t.Errorf("%s still says %q, which the set's own card made false when it gained the keep box (#1775)", rel, stale)
			}
		}
	}
}
