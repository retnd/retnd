package privacygate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/testenv"
)

var priceListClaim = regexp.MustCompile("(?i)(hold|holds|has|have) no price list")

func TestNoScreenOrAnswerSaysTheProductHoldsNoPriceListWhileTheBuildShipsOne_1559(t *testing.T) {
	testenv.SkipIfCoreWithoutApps(t)
	root := repoRoot(t)
	if _, err := os.Stat(filepath.Join(root, "core/internal/storagecost/prices.json")); err != nil {
		t.Skip("the build ships no price file, so the sentence would be true")
	}
	scanned := 0
	for _, top := range []string{"core", "apps", "ui/shared/src"} {
		err := filepath.Walk(filepath.Join(root, top), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				if info.Name() == "node_modules" || info.Name() == "generated" || info.Name() == "tests" && strings.HasSuffix(filepath.Dir(p), "core") {
					return filepath.SkipDir
				}
				return nil
			}
			ext := filepath.Ext(p)
			if (ext != ".go" && ext != ".ts" && ext != ".tsx") || strings.Contains(p, "_test.go") || strings.Contains(p, ".test.") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			scanned++
			for i, line := range strings.Split(string(b), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
					continue
				}
				if priceListClaim.MatchString(line) {
					rel, _ := filepath.Rel(root, p)
					t.Errorf("%s:%d says the product has no price list, and core/internal/storagecost ships one: %s", rel, i+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if scanned < 500 {
		t.Fatalf("scanned %d source files; an empty scan is not a clean one", scanned)
	}
}
