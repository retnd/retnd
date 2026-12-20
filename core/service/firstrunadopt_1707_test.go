package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
)

func aDeadMachinesRepository(t *testing.T, bodies ...string) (backupRoot, passphrase, newest string) {
	t.Helper()
	ctx := context.Background()

	backupRoot = t.TempDir()
	passphrase = filepath.Join(t.TempDir(), "exported.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("writing the exported passphrase: %v", err)
	}

	tree := t.TempDir()
	dying := openAdoptionDeployment(t, backupRoot, passphrase, tree, nil)

	for _, body := range bodies {
		if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte(body), 0o600); err != nil {
			t.Fatalf("writing the source: %v", err)
		}

		for _, set := range dying.state.Load().inner.RunCycle(ctx).Sets {
			if set.Set.String() == snapshotSetID && (set.Snapshot == nil || !set.Snapshot.Succeeded()) {
				t.Fatalf("the machine that dies did not reach a restore point: %v %+v", set.Err, set.Snapshot)
			}
		}
	}

	points, err := dying.ListSnapshots(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("ListSnapshots on the machine that dies: %v", err)
	}

	for _, s := range points {
		if s.LastKnownGood {
			newest = s.SnapshotID
		}
	}

	if len(points) != len(bodies) || newest == "" {
		t.Fatalf("the machine that dies holds %d snapshots and last known good %q, want %d and one of them", len(points), newest, len(bodies))
	}

	return backupRoot, passphrase, newest
}

func cleanMachineFirstCreate(t *testing.T, backupRoot, passphrase string) CreateBackupSetRequest {
	t.Helper()
	return CreateBackupSetRequest{
		SourceName:       "production",
		Name:             "uploads-tree",
		RemoteType:       "local",
		RemotePath:       filepath.Join(t.TempDir(), "gone"),
		RepositoryDomain: "production",
		RepositoryDomainDeclaration: &RepositoryDomainDeclaration{
			Isolation:        "shared",
			Passphrase:       RepositoryPassphraseRef{File: passphrase},
			Location:         backupRoot,
			MaintenanceOwner: "another-instance",
		},
		SkipConnectionCheck: true,
	}
}

func firstRunLoggingTo(t *testing.T, logTo *bytes.Buffer) (*FirstRun, string) {
	t.Helper()
	configPath, statePath := emptyInstall(t)
	fr, err := NewFirstRun(FirstRunDefaults{ConfigPath: configPath, StateDatabase: statePath, LogTo: logTo})
	if err != nil {
		t.Fatalf("NewFirstRun: %v", err)
	}
	return fr, configPath
}

func TestTheFirstConfigurationOnACleanMachineFindsTheRepositorysRestorePoints_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot, passphrase, newest := aDeadMachinesRepository(t, "the first point\n", "the newest point\n")

	var log bytes.Buffer
	fr, configPath := firstRunLoggingTo(t, &log)
	set, err := fr.CreateInitialConfig(ctx, cleanMachineFirstCreate(t, backupRoot, passphrase))
	if err != nil {
		t.Fatalf("the first configuration on the clean machine: %v", err)
	}

	if err := fr.AdoptRepositorySnapshots(ctx, set); err != nil {
		t.Fatalf("adopting the repository's points after the first configuration: %v\n%s", err, log.String())
	}

	clean := reopenLogging(t, configPath, &bytes.Buffer{})
	found, err := clean.ListSnapshots(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("ListSnapshots on the clean machine: %v", err)
	}

	var verified int
	var restorePoint string
	for _, s := range found {
		if s.Phase == "SUCCESS" && s.VerificationStatus == "passed" {
			verified++
		}
		if s.LastKnownGood {
			restorePoint = s.SnapshotID
		}
	}

	if verified != 2 {
		t.Errorf("straight after its first configuration the clean machine lists %d verified restore points of the 2 the repository holds: %+v", verified, found)
	}

	if restorePoint != newest {
		t.Errorf("the clean machine's last known good is %q, want the newest point %q", restorePoint, newest)
	}

	target := t.TempDir()
	result, err := clean.state.Load().inner.RestoreSnapshot(ctx, app.SnapshotRestoreRequest{
		SourceName: "production",
		SetName:    "uploads-tree",
		TargetPath: target,
	})
	if err != nil {
		t.Fatalf("a restore without a snapshot id straight after the first configuration failed: %v", err)
	}

	if result.SnapshotID != newest {
		t.Errorf("the restore read %s, want the newest point %s", result.SnapshotID, newest)
	}

	body, err := os.ReadFile(filepath.Join(target, "notes.txt")) //nolint:gosec // a path this test just created.
	if err != nil {
		t.Fatalf("reading what the restore wrote: %v", err)
	}

	if string(body) != "the newest point\n" {
		t.Errorf("the restore wrote %q, want the newest point's content", body)
	}
}

func TestAFirstRunAdoptionThatFailsKeepsTheSetAndSaysARunWillDoIt_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot, passphrase, _ := aDeadMachinesRepository(t, "the only point\n")

	var log bytes.Buffer
	fr, configPath := firstRunLoggingTo(t, &log)
	set, err := fr.CreateInitialConfig(ctx, cleanMachineFirstCreate(t, backupRoot, passphrase))
	if err != nil {
		t.Fatalf("the first configuration on the clean machine: %v", err)
	}

	if err := os.WriteFile(passphrase, []byte("not-the-passphrase-this-repository-was-made-with"), 0o600); err != nil {
		t.Fatalf("replacing the passphrase: %v", err)
	}

	err = fr.AdoptRepositorySnapshots(ctx, set)
	if !errors.Is(err, ErrAdoptionPending) {
		t.Fatalf("an adoption that cannot open the repository returned %v, want one matching ErrAdoptionPending", err)
	}

	if !strings.Contains(err.Error(), "adoption pending, a run will do it") {
		t.Errorf("the error does not say a run will adopt the points: %v", err)
	}

	if !strings.Contains(log.String(), "adoption pending, a run will do it") {
		t.Errorf("the log does not say a run will adopt the points:\n%s", log.String())
	}

	clean := reopenLogging(t, configPath, &bytes.Buffer{})
	sets, err := clean.ListBackupSets(ctx)
	if err != nil {
		t.Fatalf("ListBackupSets after a failed adoption: %v", err)
	}

	kept := false
	for _, s := range sets {
		if s.ID == snapshotSetID {
			kept = true
		}
	}

	if !kept {
		t.Errorf("a failed adoption undid the set the first configuration created: %+v", sets)
	}
}

type createLockProbe struct {
	mu   sync.Mutex
	fr   *FirstRun
	seen int
	held int
}

func (p *createLockProbe) Write(line []byte) (int, error) {
	if !bytes.Contains(line, []byte("adopted:")) {
		return len(line), nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.fr == nil {
		return len(line), nil
	}

	free := p.fr.createMu.TryLock()
	if free {
		p.fr.createMu.Unlock()
	}

	p.seen++
	if !free {
		p.held++
	}

	return len(line), nil
}

func TestTheFirstRunAdoptsWithoutHoldingTheCreateLock_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot, passphrase, _ := aDeadMachinesRepository(t, "the only point\n")

	probe := &createLockProbe{}
	configPath, statePath := emptyInstall(t)
	fr, err := NewFirstRun(FirstRunDefaults{ConfigPath: configPath, StateDatabase: statePath, LogTo: probe})
	if err != nil {
		t.Fatalf("NewFirstRun: %v", err)
	}

	probe.mu.Lock()
	probe.fr = fr
	probe.mu.Unlock()

	set, err := fr.CreateInitialConfig(ctx, cleanMachineFirstCreate(t, backupRoot, passphrase))
	if err != nil {
		t.Fatalf("the first configuration on the clean machine: %v", err)
	}

	if err := fr.AdoptRepositorySnapshots(ctx, set); err != nil {
		t.Fatalf("adopting after the first configuration: %v", err)
	}

	probe.mu.Lock()
	defer probe.mu.Unlock()

	if probe.seen == 0 {
		t.Fatal("the first run adopted nothing, so this test can't say what it held while adopting")
	}

	if probe.held != 0 {
		t.Errorf("%d of the %d adoption log lines were written while the first run held its create lock: a second submission would wait on verifying the repository's points", probe.held, probe.seen)
	}
}

func TestAFirstRunArtifactSetHasNothingToAdopt_1707(t *testing.T) {
	var log bytes.Buffer
	fr, _ := firstRunLoggingTo(t, &log)
	if err := fr.AdoptRepositorySnapshots(context.Background(), BackupSet{ID: "nas/docs", SourceName: "nas", Name: "docs", Engine: "artifact"}); err != nil {
		t.Errorf("an artifact set's first run tried to adopt snapshots: %v", err)
	}
}

func TestAFirstRunOnABrandNewRepositoryHasNothingToAdoptAndSaysNothing_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	for name, location := range map[string]func(t *testing.T) string{
		"an empty backup root":       func(t *testing.T) string { return t.TempDir() },
		"a backup root not made yet": func(t *testing.T) string { return filepath.Join(t.TempDir(), "backups") },
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			fr, _ := firstRunLoggingTo(t, &log)
			set, err := fr.CreateInitialConfig(ctx, CreateBackupSetRequest{
				SourceName:          "production",
				Name:                "uploads-tree",
				RemoteType:          "local",
				RemotePath:          t.TempDir(),
				RepositoryDomain:    "home",
				SkipConnectionCheck: true,
				RepositoryDomainDeclaration: &RepositoryDomainDeclaration{
					Isolation:          "isolated",
					GeneratePassphrase: true,
					Location:           location(t),
				},
			})
			if err != nil {
				t.Fatalf("the first configuration on a brand-new repository: %v", err)
			}

			if err := fr.AdoptRepositorySnapshots(ctx, set); err != nil {
				t.Errorf("a repository that does not exist yet has nothing to adopt, but adopting returned: %v", err)
			}

			if strings.Contains(log.String(), "adoption pending") || strings.Contains(log.String(), "repository not found") {
				t.Errorf("the log calls the first create's adoption pending when there was nothing to adopt:\n%s", log.String())
			}
		})
	}
}
