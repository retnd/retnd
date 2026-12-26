package state

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/testenv"
)

type listingDecision1707 struct {
	calls  int
	reason string
}

var recordListings1707 = map[string]listingDecision1707{
	"core/internal/app/artifacts.go":               {2, "the operator lists backups and must see the ones retention deleted, marked as such"},
	"core/internal/app/assurancehook.go":           {1, "filters through state.ExistingBackups before counting failing copies"},
	"core/internal/app/cycle.go":                   {2, "the walk hands each row to processArtifact, which leaves a COMPLETE row alone, and the reused-name clearing reads QUARANTINED rows, which are never deleted backups"},
	"core/internal/app/fetch.go":                   {2, "the walk acts by state, and the dry run names every known file so a reused name reads as known"},
	"core/internal/app/prune.go":                   {1, "existingBackups, the one function every reader of existing backups goes through"},
	"core/internal/app/retire.go":                  {1, "retiring one artifact reads the set's rows to find a successor and newerGood refuses a deleted backup, so a deleted one never supersedes a failed one"},
	"core/internal/app/scrubbudget.go":             {2, "both reads pass through state.ExistingBackups before scheduling"},
	"core/internal/app/unconfigured.go":            {1, "stranded artifacts of a removed set: the question is whether any row exists to remove or repoint"},
	"core/internal/reconcile/reconcile.go":         {1, "reconcile reads every row to give a deleted backup its own verdict instead of lost"},
	"core/internal/recoverytest/recoverytest.go":   {1, "filters through state.ExistingBackups before choosing a backup to restore-test"},
	"core/internal/revalidate/revalidate.go":       {1, "the selectors drop deleted backups themselves, so the pass cannot be starved by them"},
	"core/service/backupsetremove.go":              {1, "removing a set deletes every row of it, and a deleted backup's row goes with the set like any other"},
	"core/service/backupsetrepoint.go":             {2, "repointing a set rewrites the remote path of every row it owns, and a deleted backup's row keeps the set's identity like any other"},
	"core/service/encryptexisting.go":              {1, "acts per ACTIVE copy, and a deleted backup has none"},
	"core/service/reencrypt.go":                    {1, "acts per ACTIVE copy, and a deleted backup has none"},
	"core/tests/compat/capture_state.go":           {1, "test harness"},
	"core/tests/compat/capture_upgrade.go":         {1, "test harness"},
	"core/tests/crashmatrix/harness/decorators.go": {1, "test harness"},
}

var existingReaders1707 = map[string]string{
	"core/internal/app/health.go":                "existingBackups(",
	"core/internal/app/tierguard.go":             "existingBackups(",
	"core/internal/app/retention.go":             "existingBackups(",
	"core/internal/app/unconfigured.go":          "existingBackups(",
	"core/internal/app/scrubbudget.go":           "ExistingBackups(",
	"core/internal/app/assurancehook.go":         "ExistingBackups(",
	"core/internal/recoverytest/recoverytest.go": "ExistingBackups(",
}

func TestEveryListingOfRecordsDecidesAboutDeletedBackups_1707(t *testing.T) {
	testenv.SkipIfCoreWithoutApps(t)
	root := filepath.Join("..", "..", "..")
	call := regexp.MustCompile(`\.(ListByBackupSet|ListByState)\(`)
	found := map[string]int{}
	for _, top := range []string{"core", "apps"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if n := len(call.FindAll(body, -1)); n > 0 {
				rel, _ := filepath.Rel(root, path)
				found[filepath.ToSlash(rel)] = n
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for file, n := range found {
		decision, ok := recordListings1707[file]
		if !ok {
			t.Errorf("%s lists records %d time(s) without deciding about backups retention deleted: route it through state.ExistingBackups (or app existingBackups), or add it to recordListings1707 with the reason it needs them", file, n)
			continue
		}
		if decision.calls != n || decision.reason == "" {
			t.Errorf("%s lists records %d time(s), the decision covers %d: decide about the new listing", file, n, decision.calls)
		}
	}
	for file := range recordListings1707 {
		if _, ok := found[file]; !ok {
			t.Errorf("%s no longer lists records: drop it from recordListings1707", file)
		}
	}
	for file, needle := range existingReaders1707 {
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), needle) {
			t.Errorf("%s counts backups and must read them through %s", file, needle)
		}
	}
}
