package packaging

import (
	"os"
	"strings"
	"testing"
)

func TestTheStoreListingsSayThatTheSourceFileIsDeletedAndIncrementalSetsAreLeftAlone_1559(t *testing.T) {
	for _, rel := range []string{"apps/truenas/catalog/app.yaml", "apps/unraid/template/retnd.xml"} {
		data, err := os.ReadFile(Path(rel))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(data)), " ")
		for _, phrase := range []string{"it deletes the source file", "never deletes from its source"} {
			if !strings.Contains(text, phrase) {
				t.Errorf("%s does not say %q", rel, phrase)
			}
		}
	}
}
