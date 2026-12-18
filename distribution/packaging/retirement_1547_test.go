package packaging

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestTheRenameOverlapIsGone_1547(t *testing.T) {
	for _, path := range []string{"renameoverlap.go", "../../core/legacypath"} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s still exists, but the rename compatibility windows it served are closed and nothing may read it", path)
		}
	}

	canonical := reflect.TypeOf(Canonical{})
	if _, ok := canonical.FieldByName("RetainedBinaries"); ok {
		t.Errorf("Canonical still has RetainedBinaries, which is empty in canonical.json and so can only mislead a reader")
	}
	for _, method := range []string{"KnowsBinary", "BinarySpellings", "CommandSpellings", "sameEntrypoint"} {
		if _, ok := canonical.MethodByName(method); ok {
			t.Errorf("Canonical still has %s, which only exists to widen a comparison by the retained binaries", method)
		}
	}

	raw, err := os.ReadFile("canonical.json")
	if err != nil {
		t.Fatalf("read canonical.json: %v", err)
	}
	if strings.Contains(string(raw), "retainedBinaries") {
		t.Errorf("canonical.json still declares retainedBinaries")
	}
}
