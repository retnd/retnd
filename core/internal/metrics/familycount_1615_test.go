package metrics_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

var documentedFamilyCount = regexp.MustCompile("(\\d+)\\s+families\\s+plus\\s+`retnd_scrape_rejected_total`")

func TestDeploymentDocNamesTheFamilyCountTheExpositionRenders_1615(t *testing.T) {
	families := map[string]bool{}
	for _, m := range typePattern.FindAllStringSubmatch(goldenExpositionText(t), -1) {
		families[m[1]] = true
	}
	if !families["retnd_scrape_rejected_total"] {
		t.Fatal("the golden exposition lost retnd_scrape_rejected_total, so the count below is not the one the doc states")
	}
	delete(families, "retnd_scrape_rejected_total")

	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "deployment.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := documentedFamilyCount.FindSubmatch(doc)
	if m == nil {
		t.Fatal("docs/deployment.md no longer says how many families the exposition has next to retnd_scrape_rejected_total")
	}
	documented, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if documented != len(families) {
		t.Errorf("docs/deployment.md says %d families plus retnd_scrape_rejected_total, and a fully loaded scrape renders %d", documented, len(families))
	}
}
