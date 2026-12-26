package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func incrementalFileWith(t *testing.T, line string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/engine-kopia.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const anchor = "engine: kopia\n"
	at := strings.Index(string(raw), anchor)
	if at < 0 {
		t.Fatal("the fixture has no incremental set")
	}
	indent := string(raw[strings.LastIndex(string(raw[:at]), "\n")+1 : at])
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := string(raw[:at+len(anchor)]) + indent + line + "\n" + string(raw[at+len(anchor):])
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMaxEntriesIsReadFromTheFileAndWrittenBack_1871(t *testing.T) {
	cfg, err := Load(incrementalFileWith(t, "max_entries: 500000"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "max_entries: 500000") {
		t.Errorf("max_entries did not survive a read and a write:\n%s", out)
	}
}

func TestAFileWithoutMaxEntriesGainsNone_1871(t *testing.T) {
	cfg, err := Load("testdata/engine-kopia.yaml")
	if err != nil {
		t.Fatal(err)
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "max_entries") {
		t.Errorf("a file that never named max_entries came back with it:\n%s", out)
	}
}

func TestValidateRefusesANegativeMaxEntries_1871(t *testing.T) {
	c := incrementalConfig()
	c.Sources[0].BackupSets[1].MaxEntries = -1
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "max_entries") {
		t.Errorf("max_entries: -1 was answered with %v, want a refusal naming the key", err)
	}
	c = incrementalConfig()
	c.Sources[0].BackupSets[1].MaxEntries = 1
	mustValidate(t, &c)
}

func TestValidateRefusesMaxEntriesOnAnArtifactSet_1871(t *testing.T) {
	c := incrementalConfig()
	c.Sources[0].BackupSets[0].MaxEntries = 10
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "max_entries") || !strings.Contains(err.Error(), "kopia") {
		t.Errorf("max_entries on an artifact set was answered with %v, want a refusal naming the key and the engine it belongs to", err)
	}
}
