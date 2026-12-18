package service

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func guardFixture1704(engine string) string {
	return "poll_interval: 15m\n" +
		"sources:\n" +
		"  - id: production\n" +
		"    backup_sets:\n" +
		"      - id: postgres-primary\n" +
		engine +
		"        remote:\n          type: local\n" +
		"        remote_path: /srv/in\n" +
		"      - id: orders\n" +
		"        remote:\n          type: local\n" +
		"        remote_path: /srv/orders\n"
}

func TestWriteConfig1704_RefusesAWriteThatChangesAnExistingSetsEngine(t *testing.T) {
	cases := []struct {
		name          string
		before, after string
	}{
		{"artifact to kopia", guardFixture1704(""), guardFixture1704("        engine: kopia\n")},
		{"explicit artifact to kopia", guardFixture1704("        engine: artifact\n"), guardFixture1704("        engine: kopia\n")},
		{"kopia to artifact", guardFixture1704("        engine: kopia\n"), guardFixture1704("        engine: artifact\n")},
		{"kopia to an absent key", guardFixture1704("        engine: kopia\n"), guardFixture1704("")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tc.before), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			err := writeConfigBytesAtomically(path, []byte(tc.after))
			if err == nil {
				t.Fatalf("a write that changed production/postgres-primary's engine was accepted")
			}
			if !strings.Contains(err.Error(), "production/postgres-primary") || !strings.Contains(err.Error(), "twin") {
				t.Errorf("the refusal has to name the set and point at the twin: %v", err)
			}
			got, _ := os.ReadFile(path)
			if string(got) != tc.before {
				t.Errorf("a refused write changed the file:\n%s", got)
			}
		})
	}
}

func TestWriteConfig1704_AllowsWritesThatLeaveEveryEngineAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	before := guardFixture1704("")
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	same := strings.Replace(before, "15m", "30m", 1)
	if err := writeConfigBytesAtomically(path, []byte(same)); err != nil {
		t.Errorf("a write that changed no engine was refused: %v", err)
	}

	withAnother := same + "  - id: staging\n    backup_sets:\n      - id: uploads\n        engine: kopia\n        remote:\n          type: local\n        remote_path: /srv/up\n"
	if err := writeConfigBytesAtomically(path, []byte(withAnother)); err != nil {
		t.Errorf("a write that added a new incremental set was refused: %v", err)
	}

	fresh := filepath.Join(t.TempDir(), "new.yaml")
	if err := writeConfigBytesAtomically(fresh, []byte(before)); err != nil {
		t.Errorf("the first write of a file was refused: %v", err)
	}
}

func TestUpdateBackupSetRequest1704_NamesNoFieldThatChangesAnEngine(t *testing.T) {
	typ := reflect.TypeOf(UpdateBackupSetRequest{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.ToLower(typ.Field(i).Name)
		for _, forbidden := range []string{"engine", "uuid", "repositorydomain"} {
			if strings.Contains(name, forbidden) {
				t.Errorf("UpdateBackupSetRequest.%s would let an edit change what an existing set is", typ.Field(i).Name)
			}
		}
	}
}
