package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/obs"
)

func TestAdoptRepositorySnapshots_ABrandNewRepositoryHasNothingToAdopt_1707(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		ready func(t *testing.T, backupRoot string)
	}{
		{"the backup root exists and holds nothing", func(*testing.T, string) {}},
		{"the backup root is not there yet", func(t *testing.T, backupRoot string) {
			if err := os.Remove(backupRoot); err != nil {
				t.Fatalf("removing the empty backup root: %v", err)
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg, bs, _ := incrementalDeployment(t)
			tc.ready(t, cfg.Capacity.BackupRoot)

			var stream bytes.Buffer
			svc, _ := incrementalService(t, cfg)
			svc.Logger = obs.New(&stream, obs.LevelInfo)

			report, err := svc.AdoptRepositorySnapshots(context.Background(), "production", bs.Name)
			if err != nil {
				t.Fatalf("adopting into a repository that was never created returned %v, want nil: there is nothing to adopt", err)
			}

			if len(report.Verdicts) != 0 {
				t.Errorf("a repository that was never created produced verdicts: %+v", report.Verdicts)
			}

			if strings.Contains(stream.String(), "repository not found") {
				t.Errorf("the log reports an error for a repository that simply does not exist yet:\n%s", stream.String())
			}

			if _, statErr := os.Stat(filepath.Join(cfg.Capacity.BackupRoot, "production")); statErr == nil {
				t.Errorf("adopting created something under the backup root; only the first run may create the repository")
			}
		})
	}
}

func TestAdoptRepositorySnapshots_ARepositoryThatCannotBeOpenedStillFails_1707(t *testing.T) {
	t.Parallel()

	cfg, bs, sourceDir := incrementalDeployment(t)
	svc, _ := incrementalService(t, cfg)
	seedTree(t, sourceDir, map[string][]byte{"index.txt": incompressibleBytes(8<<10, 1707)})

	if set := svc.RunCycle(context.Background()).Sets[0]; set.Err != nil || set.Snapshot == nil || !set.Snapshot.Succeeded() {
		t.Fatalf("precondition: the first run did not create the repository: %v %+v", set.Err, set.Snapshot)
	}

	if err := os.WriteFile(cfg.RepositoryDomains[0].PassphraseRef.File, []byte("not-the-passphrase-this-repository-was-made-with"), 0o600); err != nil {
		t.Fatalf("replacing the passphrase: %v", err)
	}

	_, err := svc.AdoptRepositorySnapshots(context.Background(), "production", bs.Name)
	if err == nil {
		t.Fatal("adopting with a passphrase the repository does not accept returned nil")
	}

	if errors.Is(err, backupengine.ErrRepositoryNotFound) {
		t.Errorf("a wrong passphrase was reported as a repository that does not exist: %v", err)
	}
}
