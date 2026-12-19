package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
)

func freshLocalSource(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "sources", "docs")
	if err := os.MkdirAll(filepath.Join(src, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a", "one.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return src
}

func firstCreateDeclaring(src string, declaration *RepositoryDomainDeclaration) CreateBackupSetRequest {
	return CreateBackupSetRequest{
		SourceName:                  "nas",
		Name:                        "docs",
		RemoteType:                  "local",
		RemotePath:                  src,
		RepositoryDomain:            "home",
		RepositoryDomainDeclaration: declaration,
	}
}

func backupRootBeside(src string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(src)), "backups")
}

func freshFirstCreate(t *testing.T) CreateBackupSetRequest {
	t.Helper()
	src := freshLocalSource(t)
	return firstCreateDeclaring(src, generatedIsolatedAt(src))
}

func generatedIsolatedAt(src string) *RepositoryDomainDeclaration {
	return &RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true, Location: backupRootBeside(src)}
}

func declaredDomainIn(t *testing.T, configPath, id string) (config.RepositoryDomainConfig, bool) {
	t.Helper()
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	for _, d := range cfg.RepositoryDomains {
		if d.ID == id {
			return d, true
		}
	}
	return config.RepositoryDomainConfig{}, false
}

func passphraseFilesBeside(t *testing.T, configPath string) []string {
	t.Helper()
	entries, err := os.ReadDir(repositoryPassphrasesDir(configPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestTheFirstCreateDeclaresTheDomainItNames_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)

	req := freshFirstCreate(t)
	set, err := fr.CreateInitialConfig(context.Background(), req)
	if err != nil {
		t.Fatalf("a first create that names a domain and carries its isolation and a generated passphrase was refused: %v", err)
	}
	if set.Engine != "kopia" || set.RepositoryDomain != "home" {
		t.Fatalf("the first set is engine %q in domain %q, want kopia in home", set.Engine, set.RepositoryDomain)
	}

	declared, ok := declaredDomainIn(t, configPath, "home")
	if !ok {
		t.Fatalf("%s does not declare the domain the first create named", configPath)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Capacity.BackupRoot != req.RepositoryDomainDeclaration.Location {
		t.Errorf("the first configuration's backup root is %q, want the location the declaration named, %q", cfg.Capacity.BackupRoot, req.RepositoryDomainDeclaration.Location)
	}
	if declared.Isolation != "isolated" {
		t.Errorf("the declared domain's isolation is %q, want the isolated the create carried", declared.Isolation)
	}
	if declared.Passphrase.File != generatedPassphrasePath(configPath, "home") {
		t.Errorf("the declared domain's passphrase file is %q, want the generated %q", declared.Passphrase.File, generatedPassphrasePath(configPath, "home"))
	}
	info, err := os.Stat(generatedPassphrasePath(configPath, "home"))
	if err != nil {
		t.Fatalf("the generated passphrase is not beside the configuration: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the generated passphrase is mode %o, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), readGeneratedPassphrase(t, configPath, "home")) {
		t.Fatal("the first configuration carries the passphrase itself")
	}

	var log bytes.Buffer
	svc := reopenLogging(t, configPath, &log)
	report := svc.state.Load().inner.RunCycle(context.Background())
	ran := false
	for _, s := range report.Sets {
		if s.Set.String() != "nas/docs" {
			continue
		}
		ran = true
		if s.Err != nil || s.Snapshot == nil || s.Snapshot.Err != nil || !s.Snapshot.Succeeded() {
			t.Fatalf("the first run on the defaults left no restore point: %+v", s)
		}
	}
	if !ran {
		t.Fatal("the first cycle did not run nas/docs")
	}
	health := repositoryNamed(t, svc, "home")
	if !health.CredentialsValid || !health.Writable {
		t.Errorf("the generated passphrase did not open the repository the first run created: %+v", health)
	}
	if health.State != "DEGRADED" || health.PassphraseCustody != passphraseCustodyGenerated {
		t.Errorf("the domain the first create declared reads %s with custody %q, want DEGRADED and generated until the export is confirmed: %+v", health.State, health.PassphraseCustody, health)
	}
}

func TestTheFirstCreateSaysWhatToTypeAndWritesNothing_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	for _, tc := range []struct {
		name  string
		req   func(src string) CreateBackupSetRequest
		wants []string
	}{
		{
			name:  "a named domain with no answers",
			req:   func(src string) CreateBackupSetRequest { return firstCreateDeclaring(src, nil) },
			wants: []string{"home", "--repository-isolation", "--generate-repository-passphrase"},
		},
		{
			name: "no domain at all on the default engine",
			req: func(src string) CreateBackupSetRequest {
				req := firstCreateDeclaring(src, nil)
				req.RepositoryDomain = ""
				return req
			},
			wants: []string{"--repository-domain", "--repository-isolation", "--generate-repository-passphrase"},
		},
		{
			name: "no isolation answer",
			req: func(src string) CreateBackupSetRequest {
				return firstCreateDeclaring(src, &RepositoryDomainDeclaration{GeneratePassphrase: true, Location: backupRootBeside(src)})
			},
			wants: []string{"isolation", "shared", "isolated"},
		},
		{
			name: "no passphrase answer",
			req: func(src string) CreateBackupSetRequest {
				return firstCreateDeclaring(src, &RepositoryDomainDeclaration{Isolation: "isolated", Location: backupRootBeside(src)})
			},
			wants: []string{"passphrase"},
		},
		{
			name: "a reference and a generated passphrase both",
			req: func(src string) CreateBackupSetRequest {
				return firstCreateDeclaring(src, &RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true, Passphrase: RepositoryPassphraseRef{Env: "HOME_PASSPHRASE"}, Location: backupRootBeside(src)})
			},
			wants: []string{"not both"},
		},
		{
			name: "nowhere to store the repository yet",
			req: func(src string) CreateBackupSetRequest {
				return firstCreateDeclaring(src, &RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true})
			},
			wants: []string{"--repository-location"},
		},
		{
			name: "a relative location",
			req: func(src string) CreateBackupSetRequest {
				return firstCreateDeclaring(src, &RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true, Location: "backups"})
			},
			wants: []string{"absolute"},
		},
		{
			name: "a declaration on an artifact set",
			req: func(src string) CreateBackupSetRequest {
				req := firstCreateDeclaring(src, generatedIsolatedAt(src))
				req.Engine = "artifact"
				req.LocalPath = filepath.Join(filepath.Dir(src), "artifacts")
				req.CompletionStrategy = "marker"
				return req
			},
			wants: []string{"artifact"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fr, configPath, _ := newTestFirstRun(t)
			_, err := fr.CreateInitialConfig(context.Background(), tc.req(freshLocalSource(t)))
			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("err = %v, want ErrInvalidRequest", err)
			}
			for _, want := range tc.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q: %v", want, err)
				}
			}
			if _, statErr := os.Stat(configPath); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("a refused first create wrote %s", configPath)
			}
			if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
				t.Errorf("a refused first create left %v beside the configuration", names)
			}
		})
	}
}

func TestTheFirstCreateWithTheEngineOffRefusesTheDeclaration_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "0")
	fr, configPath, _ := newTestFirstRun(t)
	req := freshFirstCreate(t)
	req.Engine = "kopia"
	if _, err := fr.CreateInitialConfig(context.Background(), req); err == nil {
		t.Fatal("a first create declared an incremental domain with the incremental engine turned off")
	}
	if _, statErr := os.Stat(configPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a refused first create wrote %s", configPath)
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a refused first create left %v beside the configuration", names)
	}
}

func TestTheFirstCreateNeverReusesAPassphraseFileAlreadyThere_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	left := generatedPassphrasePath(configPath, "home")
	if err := os.MkdirAll(filepath.Dir(left), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(left, []byte("a passphrase a removed domain left behind\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := fr.CreateInitialConfig(context.Background(), freshFirstCreate(t))
	if !errors.Is(err, ErrRepositoryPassphraseExists) {
		t.Fatalf("err = %v, want ErrRepositoryPassphraseExists", err)
	}
	if _, statErr := os.Stat(configPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a refused first create wrote %s", configPath)
	}
	if got := readFileForTest(t, left); got != "a passphrase a removed domain left behind\n" {
		t.Errorf("the passphrase already there was replaced: %q", got)
	}
}

func TestTheFirstCreateDiscardsTheGeneratedPassphraseWhenTheWriteFails_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	restore := writeConfigPayload
	writeConfigPayload = func(*os.File, []byte) error { return fmt.Errorf("no space left on device") }
	t.Cleanup(func() { writeConfigPayload = restore })

	src := freshLocalSource(t)
	if _, err := fr.CreateInitialConfig(context.Background(), firstCreateDeclaring(src, generatedIsolatedAt(src))); err == nil {
		t.Fatal("the first create reported success over a write that failed")
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a first create whose configuration was never written kept %v", names)
	}

	writeConfigPayload = restore
	if _, err := fr.CreateInitialConfig(context.Background(), firstCreateDeclaring(src, generatedIsolatedAt(src))); err != nil {
		t.Fatalf("the same create with the write working: %v", err)
	}
	if _, ok := declaredDomainIn(t, configPath, "home"); !ok {
		t.Fatal("the retried first create did not declare its domain")
	}
}

func TestTheFirstCreateStillRefusesAJournalThatHoldsBackups_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, statePath := newTestFirstRun(t)
	populatedJournal(t, statePath)

	_, err := fr.CreateInitialConfig(context.Background(), freshFirstCreate(t))
	if !errors.Is(err, ErrConfigLostOverJournal) {
		t.Fatalf("err = %v, want ErrConfigLostOverJournal", err)
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a first create refused for its journal generated %v", names)
	}
}

func TestTheConfiguredCreateDeclaresTheDomainItNamesTheSameWay_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc, configPath := openTestService(t)
	ctx := context.Background()

	req := firstCreateDeclaring(freshLocalSource(t), &RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true})
	req.SourceName = "production"
	req.RepositoryDomain = "vault"
	req.SkipConnectionCheck = true
	created, err := svc.CreateBackupSet(ctx, req)
	if err != nil {
		t.Fatalf("a configured create that names a new domain and carries its answers was refused: %v", err)
	}
	if created.Set.RepositoryDomain != "vault" {
		t.Fatalf("the set is in domain %q, want vault", created.Set.RepositoryDomain)
	}
	declared, ok := declaredDomainIn(t, configPath, "vault")
	if !ok || declared.Isolation != "isolated" || declared.Passphrase.File != generatedPassphrasePath(configPath, "vault") {
		t.Fatalf("the configured create did not declare vault as it was asked to: %+v (found %v)", declared, ok)
	}
	if health := repositoryNamed(t, svc, "vault"); health.PassphraseCustody != passphraseCustodyGenerated {
		t.Errorf("vault reads custody %q, want generated", health.PassphraseCustody)
	}

	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	again := firstCreateDeclaring(freshLocalSource(t), &RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true})
	again.SourceName = "production"
	again.Name = "docs-two"
	again.RepositoryDomain = "vault"
	again.SkipConnectionCheck = true
	if _, err := svc.CreateBackupSet(ctx, again); !errors.Is(err, ErrRepositoryDomainExists) {
		t.Fatalf("declaring a domain the configuration already declares: err = %v, want ErrRepositoryDomainExists", err)
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a refused declaration rewrote the configuration")
	}
}

func TestTheFirstCreateNeverClaimsARepositoryAnotherInstanceMaintains_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	req := freshFirstCreate(t)
	dir, err := backupengine.ReservedLocalStateDir(req.RepositoryDomainDeclaration.Location)
	if err != nil {
		t.Fatal(err)
	}
	store, err := backupengine.NewFileMaintenanceOwnershipStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(context.Background(), backupengine.MaintenanceOwnership{Domain: model.RepositoryDomainID("home"), Owner: backupengine.MaintenanceOwner("the-machine-that-died")}); err != nil {
		t.Fatalf("planting the ownership record: %v", err)
	}

	_, err = fr.CreateInitialConfig(context.Background(), req)
	if !errors.Is(err, ErrRepositoryDomainMaintainedElsewhere) {
		t.Fatalf("err = %v, want ErrRepositoryDomainMaintainedElsewhere", err)
	}
	if _, statErr := os.Stat(configPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a refused first create wrote %s", configPath)
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a refused first create left %v beside the configuration", names)
	}
}

func TestTheFirstCreatePutsThePassphraseOnNoSurface_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	ctx := context.Background()
	src := freshLocalSource(t)

	var said []string
	keep := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("encoding an answer: %v", err)
		}
		said = append(said, string(raw))
	}
	set, err := fr.CreateInitialConfig(ctx, firstCreateDeclaring(src, generatedIsolatedAt(src)))
	if err != nil {
		t.Fatal(err)
	}
	keep(set)
	if _, err := fr.CreateInitialConfig(ctx, firstCreateDeclaring(src, generatedIsolatedAt(src))); err == nil {
		t.Fatal("a second first create succeeded")
	} else {
		said = append(said, err.Error())
	}

	var log bytes.Buffer
	svc := reopenLogging(t, configPath, &log)
	keep(repositoryNamed(t, svc, "home"))
	activity, _, err := svc.ListActivity(ctx, 500, "")
	if err != nil {
		t.Fatalf("ListActivity: %v", err)
	}
	keep(activity)

	passphrase := readGeneratedPassphrase(t, configPath, "home")
	surfaces := map[string][]byte{
		"the structured log":                  log.Bytes(),
		"what the first create answered with": []byte(strings.Join(said, "\n")),
	}
	allowed := map[string]bool{generatedPassphrasePath(configPath, "home"): true}
	for _, root := range []string{filepath.Dir(filepath.Dir(configPath)), backupRootBeside(src)} {
		if err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || allowed[path] {
				return err
			}
			raw, rerr := os.ReadFile(path) //nolint:gosec // every file under this test's own deployment.
			if rerr != nil {
				return rerr
			}
			surfaces["the file "+path] = raw
			return nil
		}); err != nil {
			t.Fatalf("walking the deployment: %v", err)
		}
	}
	for name, raw := range surfaces {
		if carriesPassphrase(raw, passphrase) {
			t.Errorf("the generated passphrase is in %s", name)
		}
	}
	planted := append([]byte(strings.Join(said, "\n")), []byte("planted "+passphrase)...)
	if !carriesPassphrase(planted, passphrase) {
		t.Fatal("the scan does not find a planted passphrase, so the test above proves nothing")
	}
}

func plantMaintenanceRecordUnder(t *testing.T, backupRoot, domain, owner string) {
	t.Helper()
	dir, err := backupengine.ReservedLocalStateDir(backupRoot)
	if err != nil {
		t.Fatal(err)
	}
	store, err := backupengine.NewFileMaintenanceOwnershipStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(context.Background(), backupengine.MaintenanceOwnership{Domain: model.RepositoryDomainID(domain), Owner: backupengine.MaintenanceOwner(owner)}); err != nil {
		t.Fatalf("planting the ownership record: %v", err)
	}
}

func TestACleanMachineDeclaresTheDomainADeadMachineMaintainedOnItsFirstCreate_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	ctx := context.Background()
	req := freshFirstCreate(t)
	plantMaintenanceRecordUnder(t, req.RepositoryDomainDeclaration.Location, "home", "the-machine-that-died")

	_, err := fr.CreateInitialConfig(ctx, req)
	if !errors.Is(err, ErrRepositoryDomainMaintainedElsewhere) {
		t.Fatalf("err = %v, want ErrRepositoryDomainMaintainedElsewhere", err)
	}
	for _, want := range []string{"the-machine-that-died", "--repository-owner another-instance", "maintenance_owner"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "repository create") {
		t.Errorf("the refusal sends a deployment with no configuration to repository create, which refuses without one: %v", err)
	}

	req.RepositoryDomainDeclaration.MaintenanceOwner = "another-instance"
	req.RepositoryDomainDeclaration.GeneratePassphrase = false
	req.RepositoryDomainDeclaration.Passphrase = RepositoryPassphraseRef{File: passphraseFile(t)}
	if _, err := fr.CreateInitialConfig(ctx, req); err != nil {
		t.Fatalf("a first create declaring a domain another instance maintains was refused: %v", err)
	}
	declared, ok := declaredDomainIn(t, configPath, "home")
	if !ok {
		t.Fatal("the first create did not declare home")
	}
	if declared.Maintenance.Enabled == nil || *declared.Maintenance.Enabled {
		t.Errorf("home was declared with its maintenance on, so this deployment would maintain a store another instance's record names: %+v", declared.Maintenance)
	}
	if held := (&app.Service{Config: &config.Config{Capacity: config.Capacity{BackupRoot: req.RepositoryDomainDeclaration.Location}}}).MaintenanceOwnerOf(ctx, "home"); held != "the-machine-that-died" {
		t.Errorf("the ownership record now names %q, want the-machine-that-died: a declaration never moves ownership", held)
	}
}

func TestTheFirstCreateRefusesAnOwnerAnswerItDoesNotKnow_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	req := freshFirstCreate(t)
	req.RepositoryDomainDeclaration.MaintenanceOwner = "the-neighbour"
	_, err := fr.CreateInitialConfig(context.Background(), req)
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("err = %v, want ErrInvalidRequest", err)
	}
	for _, want := range []string{"this", "another-instance"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	if _, statErr := os.Stat(configPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a refused first create wrote %s", configPath)
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a refused first create left %v beside the configuration", names)
	}
}

func TestTheFirstCreateLogsTheDirectoryItRefusesAndThePassphraseItGenerates_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	configPath, statePath := emptyInstall(t)
	var logged bytes.Buffer
	fr, err := NewFirstRun(FirstRunDefaults{ConfigPath: configPath, StateDatabase: statePath, LogTo: &logged})
	if err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Dir(configPath)
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configDir, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(configDir, 0o700) })

	src := freshLocalSource(t)
	_, err = fr.CreateInitialConfig(context.Background(), firstCreateDeclaring(src, generatedIsolatedAt(src)))
	if !errors.Is(err, ErrRepositorySecretsDirectoryUnsafe) {
		t.Fatalf("err = %v, want ErrRepositorySecretsDirectoryUnsafe", err)
	}
	if !strings.Contains(err.Error(), "log names the directory") {
		t.Fatalf("the refusal no longer points at the log, so this test proves nothing: %v", err)
	}
	if !strings.Contains(logged.String(), "repository_passphrase_refused") || !strings.Contains(logged.String(), configDir) {
		t.Errorf("the refusal says this deployment's log names the directory, and the first create logged:\n%s", logged.String())
	}

	if err := os.Chmod(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	logged.Reset()
	if _, err := fr.CreateInitialConfig(context.Background(), firstCreateDeclaring(src, generatedIsolatedAt(src))); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "repository_passphrase_generated") {
		t.Errorf("the first create generated a passphrase and logged nothing about it:\n%s", logged.String())
	}
	if carriesPassphrase(logged.Bytes(), readGeneratedPassphrase(t, configPath, "home")) {
		t.Fatal("the first create logged the passphrase it generated")
	}
}
