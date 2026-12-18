package compat

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
)

func enginePerSet(t *testing.T) []string {
	t.Helper()
	t.Setenv(config.IncrementalEngineEnvVar, "")
	names, err := filepath.Glob(filepath.Join("testdata", "configs", "*.yaml"))
	if err != nil {
		t.Fatalf("Glob: %v", err)
	}
	sort.Strings(names)
	var lines []string
	for _, path := range names {
		base := filepath.Base(path)
		n, err := strconv.Atoi(strings.SplitN(base, "-", 2)[0])
		if err != nil || n < 1 || n > 14 {
			continue
		}
		cfg, err := config.LoadAndValidate(path)
		if err != nil {
			lines = append(lines, fmt.Sprintf("%s refused", base))
			continue
		}
		for _, src := range cfg.Sources {
			for _, bs := range src.BackupSets {
				lines = append(lines, fmt.Sprintf("%s %s/%s engine=%s", base, src.Name, bs.Name, bs.Engine))
			}
		}
	}
	return lines
}

func TestEveryFixtureResolvesEachSetToTheEngineItHadBefore_1702(t *testing.T) {
	golden := filepath.Join("testdata", "engines-before-1702.txt")
	got := strings.Join(enginePerSet(t), "\n") + "\n"
	if os.Getenv("COMPAT_ENGINES_UPDATE") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatalf("writing %s: %v", golden, err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("reading %s: %v", golden, err)
	}
	if got != string(want) {
		t.Errorf("a compat fixture resolves a set to a different engine than it did before the default moved, which runs an existing set through the other pipeline on the next start\ngot:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(got, "engine=artifact") || !strings.Contains(got, "engine=kopia") {
		t.Errorf("the fixtures no longer hold both an artifact set and an incremental one, so this guard cannot see either kind move:\n%s", got)
	}
}
