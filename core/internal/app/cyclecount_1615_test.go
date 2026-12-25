package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"
)

var documentedCycleFamilyCount = regexp.MustCompile("the\\s+(\\d+)\\s+`retnd_cycle_\\*`")

func TestDeploymentDocNamesTheCycleFamilyCountOnceACycleHasRun_1615(t *testing.T) {
	f := newOverrunFixture1822(t)
	f.cycleTaking(2 * time.Minute)

	families := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^# TYPE (retnd_cycle_[a-z_]+)").FindAllStringSubmatch(f.svc.CycleMetrics(), -1) {
		families[m[1]] = true
	}

	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "deployment.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := documentedCycleFamilyCount.FindSubmatch(doc)
	if m == nil {
		t.Fatal("docs/deployment.md no longer says how many retnd_cycle_* families a scrape carries")
	}
	documented, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if documented != len(families) {
		t.Errorf("docs/deployment.md says %d retnd_cycle_* families, and a scrape after a cycle renders %d", documented, len(families))
	}
}
