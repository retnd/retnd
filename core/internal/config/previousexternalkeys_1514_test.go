package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/secretref"
)

func keptYAML(entries string) string {
	return minimalYAML("retained_copy_encryption:\n  mode: required\n  key_provider:\n    external:\n      file: /etc/retnd/keys/age-2026.txt\n  previous_external_keys:\n"+entries, "")
}

func TestPreviousExternalKeysResolveForReadingOnly_1514(t *testing.T) {
	c, err := loadValidated(t, keptYAML("    - file: /etc/retnd/keys/age-2025.txt\n    - command: [\"/usr/local/libexec/retnd-age-key\", \"2024\"]\n"))
	if err != nil {
		t.Fatalf("a kept list of a file and a command was refused: %v", err)
	}
	want := []secretref.Ref{{File: "/etc/retnd/keys/age-2025.txt"}, {Command: []string{"/usr/local/libexec/retnd-age-key", "2024"}}}
	if got := c.RetainedCopyEncryption.PreviousExternalKeys; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved kept list = %#v, want %#v", got, want)
	}
	if got := c.Sources[0].BackupSets[0].RetainedCopyEncryption.KeyProvider.ExternalRef(); got.File != "/etc/retnd/keys/age-2026.txt" {
		t.Errorf("the set writes under %v, want the provider and never a kept reference", got)
	}
}

func TestPreviousExternalKeysRefusals_1514(t *testing.T) {
	var many strings.Builder
	for i := 0; i < 17; i++ {
		many.WriteString("    - env: RETND_OLD_KEY_" + string(rune('A'+i)) + "\n")
	}
	cases := map[string]struct {
		body string
		want string
	}{
		"two sources in one entry": {keptYAML("    - file: /a\n      env: B\n"), "retained_copy_encryption.previous_external_keys[0]"},
		"no source":                {keptYAML("    - {}\n"), "retained_copy_encryption.previous_external_keys[0]"},
		"equal to the provider":    {keptYAML("    - file: /etc/retnd/keys/age-2026.txt\n"), "already the key provider"},
		"equal to a set's provider": {minimalYAML("retained_copy_encryption:\n  mode: required\n  key_provider:\n    managed: true\n  previous_external_keys:\n    - env: SET_KEY\n",
			"        retained_copy_encryption:\n          mode: required\n          key_provider:\n            external:\n              env: SET_KEY\n"), "already the key provider"},
		"more than sixteen": {keptYAML(many.String()), "at most 16"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := loadValidated(t, tc.body)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a refusal containing %q", err, tc.want)
			}
		})
	}
}

func TestAFileWithoutPreviousExternalKeysRemarshalsWithoutTheKey_1514(t *testing.T) {
	c, err := loadValidated(t, minimalYAML("retained_copy_encryption:\n  mode: required\n  key_provider:\n    managed: true\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.RetainedCopyEncryption.PreviousExternalKeys) != 0 {
		t.Fatalf("a file that never mentions the key resolved a kept list: %v", c.RetainedCopyEncryption.PreviousExternalKeys)
	}
	blk, _ := c.DeclaredRetainedCopyEncryption()
	if blk.PreviousExternalKeys != nil {
		t.Fatalf("the declared block grew a kept list: %v", blk.PreviousExternalKeys)
	}
}
