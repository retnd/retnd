package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
)

const generatedSetID = "vault-src/vault-tree"

func generatedPassphrasePath(configPath, domain string) string {
	return filepath.Join(filepath.Dir(configPath), "repository_passphrases", domain+".passphrase")
}

func generatedDomainRequest(id string) CreateRepositoryDomainRequest {
	return CreateRepositoryDomainRequest{
		ID:                 id,
		Description:        "Generated on a fresh install",
		Isolation:          "isolated",
		GeneratePassphrase: true,
	}
}

func readGeneratedPassphrase(t *testing.T, configPath, domain string) string {
	t.Helper()
	raw, err := os.ReadFile(generatedPassphrasePath(configPath, domain)) //nolint:gosec // a path this test's deployment owns.
	if err != nil {
		t.Fatalf("reading the generated passphrase: %v", err)
	}
	return strings.TrimSpace(string(raw))
}

func passphraseDirEntries(t *testing.T, configPath string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(configPath), "repository_passphrases"))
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

func addSetNamingDomain(t *testing.T, configPath, domain string, files map[string]string) string {
	t.Helper()
	tree := filepath.Join(filepath.Dir(configPath), "vault-tree")
	for name, body := range files {
		full := filepath.Join(tree, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(readFileForTest(t, configPath)), &doc); err != nil {
		t.Fatalf("decoding config.yaml: %v", err)
	}
	sources, _ := doc["sources"].([]any)
	doc["sources"] = append(sources, map[string]any{
		"id": "vault-src",
		"backup_sets": []any{map[string]any{
			"id":                 "vault-tree",
			"uuid":               "0b7a6c2e-5d41-4f8e-9c3a-7e2d1f6b8a90",
			"engine":             "kopia",
			"repository_domain":  domain,
			"source_consistency": "live_best_effort",
			"verification_level": "structural",
			"remote":             map[string]any{"type": "local"},
			"remote_path":        tree,
			"stale_after":        "24h",
		}},
	})
	encoded, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	return tree
}

func reopenLogging(t *testing.T, configPath string, log *bytes.Buffer) *BackupService {
	t.Helper()
	svc, cleanup, err := OpenWith(context.Background(), configPath, OpenOptions{LogTo: log})
	if err != nil {
		t.Fatalf("re-opening %s: %v", configPath, err)
	}
	t.Cleanup(func() { _ = cleanup() })
	return svc
}

func repositoryNamed(t *testing.T, svc *BackupService, domain string) RepositoryHealth {
	t.Helper()
	report, err := svc.ListRepositories(context.Background())
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	for _, r := range report.Repositories {
		if r.Domain == domain {
			return r
		}
	}
	t.Fatalf("ListRepositories does not report %s: %+v", domain, report.Repositories)
	return RepositoryHealth{}
}

func runVaultCycle(t *testing.T, svc *BackupService) error {
	t.Helper()
	report := svc.state.Load().inner.RunCycle(context.Background())
	for _, set := range report.Sets {
		if set.Set.String() != generatedSetID {
			continue
		}
		if set.Err != nil {
			return set.Err
		}
		if set.Snapshot == nil {
			return errors.New("the generated domain's set ran no snapshot pass")
		}
		if set.Snapshot.Err != nil {
			return set.Snapshot.Err
		}
		if !set.Snapshot.Succeeded() {
			return errors.New("the generated domain's set produced no restore point")
		}
		return nil
	}
	t.Fatalf("the cycle did not run %s", generatedSetID)
	return nil
}

func TestGeneratedPassphrase_IsAnOwnerOnlyFileBesideTheConfigurationAndNeverInIt_1701(t *testing.T) {
	svc := openRestoreTestService(t)
	configPath := svc.configPath

	created, err := svc.CreateRepositoryDomain(context.Background(), generatedDomainRequest("vault"))
	if err != nil {
		t.Fatalf("CreateRepositoryDomain with a generated passphrase: %v", err)
	}

	path := generatedPassphrasePath(configPath, "vault")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the generated passphrase is not at %s: %v", path, err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the generated passphrase has mode %04o, want 0600", mode)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if mode := dirInfo.Mode().Perm(); mode != 0o700 {
		t.Errorf("the passphrase directory has mode %04o, want 0700", mode)
	}

	passphrase := readGeneratedPassphrase(t, configPath, "vault")
	raw, err := hex.DecodeString(passphrase)
	if err != nil || len(raw) != 32 {
		t.Fatalf("the generated passphrase is not 32 random bytes in hex (%d bytes, %v)", len(raw), err)
	}

	text := readFileForTest(t, configPath)
	if strings.Contains(text, passphrase) {
		t.Fatalf("the generated passphrase itself is in config.yaml")
	}
	if !strings.Contains(text, "file: "+path) {
		t.Errorf("config.yaml does not declare the generated file as the domain's passphrase:\n%s", text)
	}

	if created.PassphraseCustody != "generated" {
		t.Errorf("the create reports passphrase custody %q, want generated", created.PassphraseCustody)
	}
	if created.State != "DEGRADED" {
		t.Errorf("the create reports %q, want DEGRADED", created.State)
	}
	if !strings.Contains(created.Detail, "export") {
		t.Errorf("the create's detail does not tell the operator to export the passphrase: %q", created.Detail)
	}

	if _, err := svc.CreateRepositoryDomain(context.Background(), generatedDomainRequest("second-vault")); err != nil {
		t.Fatalf("a second generated domain: %v", err)
	}
	if readGeneratedPassphrase(t, configPath, "second-vault") == passphrase {
		t.Error("two generated domains were given the same passphrase")
	}
}

func TestGeneratedPassphrase_RefusalsWriteNothing_1701(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mutum func(*CreateRepositoryDomainRequest)
		want  error
	}{
		{"no isolation, which is not a default", func(r *CreateRepositoryDomainRequest) { r.Isolation = "" }, ErrInvalidRequest},
		{"an isolation outside the two words", func(r *CreateRepositoryDomainRequest) { r.Isolation = "private" }, ErrInvalidRequest},
		{"a generated passphrase and a reference at once", func(r *CreateRepositoryDomainRequest) {
			r.Passphrase = RepositoryPassphraseRef{Env: "RETND_DOMAIN_PASSPHRASE"}
		}, ErrInvalidRequest},
		{"an id nothing can name a domain with", func(r *CreateRepositoryDomainRequest) { r.ID = "prod/main" }, ErrInvalidRequest},
		{"an id this deployment already declares", func(r *CreateRepositoryDomainRequest) { r.ID = "production" }, ErrRepositoryDomainExists},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := openRestoreTestService(t)
			before := readFileForTest(t, svc.configPath)

			req := generatedDomainRequest("vault")
			tc.mutum(&req)
			_, err := svc.CreateRepositoryDomain(context.Background(), req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("CreateRepositoryDomain(%s) = %v, want %v", tc.name, err, tc.want)
			}
			if after := readFileForTest(t, svc.configPath); after != before {
				t.Error("a refused create changed config.yaml")
			}
			if left := passphraseDirEntries(t, svc.configPath); len(left) != 0 {
				t.Errorf("a refused create left %v in the passphrase directory", left)
			}
		})
	}
}

func TestGeneratedPassphrase_RefusesADirectoryAnotherAccountCanWrite_1701(t *testing.T) {
	for _, mode := range []os.FileMode{0o770, 0o777, 0o722} {
		t.Run(mode.String(), func(t *testing.T) {
			svc := openRestoreTestService(t)
			before := readFileForTest(t, svc.configPath)
			dir := filepath.Join(filepath.Dir(svc.configPath), "repository_passphrases")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}

			_, err := svc.CreateRepositoryDomain(context.Background(), generatedDomainRequest("vault"))
			if !errors.Is(err, ErrRepositorySecretsDirectoryUnsafe) {
				t.Fatalf("generating into a %04o directory = %v, want ErrRepositorySecretsDirectoryUnsafe", mode, err)
			}
			if left := passphraseDirEntries(t, svc.configPath); len(left) != 0 {
				t.Errorf("a refused create wrote %v into a directory another account can write", left)
			}
			if after := readFileForTest(t, svc.configPath); after != before {
				t.Error("a refused create changed config.yaml")
			}
		})
	}
}

func TestGeneratedPassphrase_NeverWritesOverAPassphraseAlreadyThere_1701(t *testing.T) {
	svc := openRestoreTestService(t)
	before := readFileForTest(t, svc.configPath)
	path := generatedPassphrasePath(svc.configPath, "vault")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const leftover = "the-key-to-a-repository-somebody-removed-from-the-config"
	if err := os.WriteFile(path, []byte(leftover), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := svc.CreateRepositoryDomain(context.Background(), generatedDomainRequest("vault"))
	if !errors.Is(err, ErrRepositoryPassphraseExists) {
		t.Fatalf("generating over an existing passphrase file = %v, want ErrRepositoryPassphraseExists", err)
	}
	if got := readGeneratedPassphrase(t, svc.configPath, "vault"); got != leftover {
		t.Error("the create replaced a passphrase that was already on disk, which is a repository nobody can open again")
	}
	if after := readFileForTest(t, svc.configPath); after != before {
		t.Error("a refused create changed config.yaml")
	}
}

func TestGeneratedPassphrase_AFreshDomainTakesARunRestoresAndIsDegradedUntilTheExportIsConfirmed_1701(t *testing.T) {
	first := openRestoreTestService(t)
	configPath := first.configPath
	if _, err := first.CreateRepositoryDomain(context.Background(), generatedDomainRequest("vault")); err != nil {
		t.Fatalf("CreateRepositoryDomain: %v", err)
	}
	files := map[string]string{"index.txt": "the first file of a fresh install", "runs/2026/db.dump": strings.Repeat("restore me byte for byte ", 4096)}
	addSetNamingDomain(t, configPath, "vault", files)

	var log bytes.Buffer
	svc := reopenLogging(t, configPath, &log)
	ctx := context.Background()

	if err := runVaultCycle(t, svc); err != nil {
		t.Fatalf("the first run into the generated domain: %v", err)
	}

	got := repositoryNamed(t, svc, "vault")
	if got.State != "DEGRADED" || got.PassphraseCustody != "generated" {
		t.Fatalf("after the first run the domain reads %s with custody %q, want DEGRADED and generated: %+v", got.State, got.PassphraseCustody, got)
	}
	if !got.CredentialsValid || !got.Writable {
		t.Errorf("the generated passphrase did not open the repository the first run created: %+v", got)
	}
	if !strings.Contains(got.Detail, "only copy") {
		t.Errorf("the degraded reason does not say the only copy of the key is on this machine: %q", got.Detail)
	}

	if _, err := svc.ConfirmRepositoryPassphraseExport(ctx, "vault"); !errors.Is(err, ErrRepositoryPassphraseNotExported) {
		t.Fatalf("confirming before any export = %v, want ErrRepositoryPassphraseNotExported", err)
	}

	dest := filepath.Join(t.TempDir(), "vault.passphrase")
	exported, err := svc.ExportRepositoryPassphrase(ctx, "vault", dest)
	if err != nil {
		t.Fatalf("ExportRepositoryPassphrase: %v", err)
	}
	if exported.State != "exported" {
		t.Errorf("the export reports custody %q, want exported", exported.State)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("the export wrote nothing at %s: %v", dest, err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the exported passphrase has mode %04o, want 0600", mode)
	}
	if strings.TrimSpace(readFileForTest(t, dest)) != readGeneratedPassphrase(t, configPath, "vault") {
		t.Error("the exported file does not hold the passphrase the repository is encrypted with")
	}
	if got := repositoryNamed(t, svc, "vault"); got.State != "DEGRADED" || got.PassphraseCustody != "exported" {
		t.Errorf("an export nobody confirmed reads %s with custody %q, want DEGRADED and exported", got.State, got.PassphraseCustody)
	}

	if err := os.WriteFile(dest, []byte("somebody else's file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExportRepositoryPassphrase(ctx, "vault", dest); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("exporting over a file that exists = %v, want ErrInvalidRequest", err)
	}
	if readFileForTest(t, dest) != "somebody else's file" {
		t.Error("an export wrote over a file that was already there")
	}

	confirmed, err := svc.ConfirmRepositoryPassphraseExport(ctx, "vault")
	if err != nil {
		t.Fatalf("ConfirmRepositoryPassphraseExport: %v", err)
	}
	if confirmed.State != "confirmed" || confirmed.ConfirmedAt.IsZero() {
		t.Errorf("the confirmation reports %+v, want confirmed with a time", confirmed)
	}
	if got := repositoryNamed(t, svc, "vault"); got.State != "HEALTHY" || got.PassphraseCustody != "confirmed" {
		t.Errorf("after the confirmation the domain reads %s with custody %q, want HEALTHY and confirmed: %q", got.State, got.PassphraseCustody, got.Detail)
	}
	if got := repositoryNamed(t, reopen(t, configPath), "vault"); got.PassphraseCustody != "confirmed" || got.State != "HEALTHY" {
		t.Errorf("a second process reads custody %q and %s, so the confirmation is not durable", got.PassphraseCustody, got.State)
	}

	target := t.TempDir()
	op, err := svc.SubmitSnapshotRestore(ctx, SnapshotRestoreRequest{
		Actor:          "alice",
		IdempotencyKey: "restore-generated-1701",
		ConfigRevision: svc.ConfigRevision(),
		BackupSetID:    generatedSetID,
		TargetPath:     target,
	})
	if err != nil {
		t.Fatalf("SubmitSnapshotRestore: %v", err)
	}
	if done := waitForTerminalStatus(t, svc, op.ID); done.Status != "completed" {
		t.Fatalf("the restore ended %q: %s", done.Status, done.Error)
	}
	for name, want := range files {
		body, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(name))) //nolint:gosec // a path this test created.
		if err != nil {
			t.Errorf("the restore did not bring back %s: %v", name, err)
			continue
		}
		if string(body) != want {
			t.Errorf("the restored %s differs from the source", name)
		}
	}
}

func TestGeneratedPassphrase_ExportAndConfirmRefuseWhatTheyCannotDo_1701(t *testing.T) {
	svc := openRestoreTestService(t)
	ctx := context.Background()
	dest := filepath.Join(t.TempDir(), "out.passphrase")

	if _, err := svc.ExportRepositoryPassphrase(ctx, "production", dest); !errors.Is(err, ErrRepositoryPassphraseNotGenerated) {
		t.Errorf("exporting a passphrase the operator referenced themselves = %v, want ErrRepositoryPassphraseNotGenerated", err)
	}
	if _, err := svc.ConfirmRepositoryPassphraseExport(ctx, "production"); !errors.Is(err, ErrRepositoryPassphraseNotGenerated) {
		t.Errorf("confirming a passphrase the operator referenced themselves = %v, want ErrRepositoryPassphraseNotGenerated", err)
	}
	if _, err := svc.ExportRepositoryPassphrase(ctx, "nosuch", dest); !errors.Is(err, ErrRepositoryDomainNotFound) {
		t.Errorf("exporting an undeclared domain = %v, want ErrRepositoryDomainNotFound", err)
	}
	if _, err := svc.ConfirmRepositoryPassphraseExport(ctx, "nosuch"); !errors.Is(err, ErrRepositoryDomainNotFound) {
		t.Errorf("confirming an undeclared domain = %v, want ErrRepositoryDomainNotFound", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Error("a refused export wrote a file")
	}

	if _, err := svc.CreateRepositoryDomain(ctx, generatedDomainRequest("vault")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExportRepositoryPassphrase(ctx, "vault", "relative/out.passphrase"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("exporting to a relative path = %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.ExportRepositoryPassphrase(ctx, "vault", ""); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("exporting to nowhere = %v, want ErrInvalidRequest", err)
	}
}

func TestGeneratedPassphrase_ADeletedFileIsInvalidCredentialsAndNeverAnEmptyRepository_1701(t *testing.T) {
	for _, afterFirstRun := range []bool{false, true} {
		name := "before the first run"
		if afterFirstRun {
			name = "after the first run"
		}
		t.Run(name, func(t *testing.T) {
			first := openRestoreTestService(t)
			configPath := first.configPath
			if _, err := first.CreateRepositoryDomain(context.Background(), generatedDomainRequest("vault")); err != nil {
				t.Fatal(err)
			}
			addSetNamingDomain(t, configPath, "vault", map[string]string{"a.txt": "a file"})
			svc := reopen(t, configPath)

			if afterFirstRun {
				if err := runVaultCycle(t, svc); err != nil {
					t.Fatalf("the first run: %v", err)
				}
			}

			if err := os.Remove(generatedPassphrasePath(configPath, "vault")); err != nil {
				t.Fatal(err)
			}

			got := repositoryNamed(t, svc, "vault")
			if got.CredentialsValid {
				t.Error("a deleted passphrase file reads as valid credentials")
			}
			if got.State != "FAILING" {
				t.Errorf("a domain whose passphrase file is gone reads %s, want FAILING", got.State)
			}
			if !strings.Contains(got.Detail, "passphrase") || !strings.Contains(got.Detail, "credentials") {
				t.Errorf("the detail does not say the credentials are the problem: %q", got.Detail)
			}
			for _, wrong := range []string{"holds no repository", "could not be reached"} {
				if strings.Contains(got.Detail, wrong) {
					t.Errorf("a deleted passphrase file reads as %q: %q", wrong, got.Detail)
				}
			}

			reserved, err := backupengine.ReservedLocalDir(svc.state.Load().inner.Config.EffectiveBackupRoot(), model.RepositoryDomainID("vault"))
			if err != nil {
				t.Fatal(err)
			}
			_, statBefore := os.Stat(reserved)
			if err := runVaultCycle(t, svc); err == nil {
				t.Fatal("a run with the passphrase file deleted succeeded")
			}
			_, statAfter := os.Stat(reserved)
			if errors.Is(statBefore, os.ErrNotExist) != errors.Is(statAfter, os.ErrNotExist) {
				t.Error("a run with the passphrase file deleted created a repository")
			}
			if _, err := os.Stat(generatedPassphrasePath(configPath, "vault")); !errors.Is(err, os.ErrNotExist) {
				t.Error("something generated a replacement passphrase for a domain whose file was deleted")
			}
		})
	}
}

func TestGeneratedPassphrase_IsOnNoSurface_1701(t *testing.T) {
	first := openRestoreTestService(t)
	configPath := first.configPath
	ctx := context.Background()

	var said []string
	keep := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("encoding a response: %v", err)
		}
		said = append(said, string(raw))
	}

	created, err := first.CreateRepositoryDomain(ctx, generatedDomainRequest("vault"))
	if err != nil {
		t.Fatal(err)
	}
	keep(created)
	keep(RepositoryHealthWire(created))
	addSetNamingDomain(t, configPath, "vault", map[string]string{"a.txt": "a file"})

	var log bytes.Buffer
	svc := reopenLogging(t, configPath, &log)
	if err := runVaultCycle(t, svc); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "vault.passphrase")
	exported, err := svc.ExportRepositoryPassphrase(ctx, "vault", dest)
	if err != nil {
		t.Fatal(err)
	}
	keep(exported)
	for _, refused := range []func() error{
		func() error { _, err := svc.ExportRepositoryPassphrase(ctx, "vault", dest); return err },
		func() error { _, err := svc.CreateRepositoryDomain(ctx, generatedDomainRequest("vault")); return err },
		func() error { _, err := svc.ExportRepositoryPassphrase(ctx, "production", dest+".2"); return err },
	} {
		err := refused()
		if err == nil {
			t.Fatal("a refusal this test relies on succeeded")
		}
		said = append(said, err.Error())
	}
	confirmed, err := svc.ConfirmRepositoryPassphraseExport(ctx, "vault")
	if err != nil {
		t.Fatal(err)
	}
	keep(confirmed)
	report, err := svc.ListRepositories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keep(report)
	keep(RepositoriesWire(report))
	exposition, err := svc.HealthExposition(ctx, "test", "test")
	if err != nil {
		t.Fatalf("HealthExposition: %v", err)
	}
	said = append(said, exposition)
	activity, _, err := svc.ListActivity(ctx, 500, "")
	if err != nil {
		t.Fatalf("ListActivity: %v", err)
	}
	keep(activity)

	passphrase := readGeneratedPassphrase(t, configPath, "vault")
	surfaces := map[string][]byte{
		"the structured log":                         log.Bytes(),
		"what the service answered and refused with": []byte(strings.Join(said, "\n")),
	}
	root := filepath.Dir(configPath)
	allowed := map[string]bool{generatedPassphrasePath(configPath, "vault"): true}
	if err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || allowed[path] {
			return err
		}
		raw, rerr := os.ReadFile(path) //nolint:gosec // every file under this test's own deployment.
		if rerr != nil {
			return rerr
		}
		surfaces["the file "+strings.TrimPrefix(path, root)] = raw
		return nil
	}); err != nil {
		t.Fatalf("walking the deployment: %v", err)
	}

	for name, raw := range surfaces {
		if carriesPassphrase(raw, passphrase) {
			t.Errorf("the generated passphrase is in %s", name)
		}
	}

	for name, raw := range map[string][]byte{"a log line": log.Bytes(), "a response": []byte(strings.Join(said, "\n"))} {
		planted := append(append([]byte{}, raw...), []byte("planted "+passphrase)...)
		if !carriesPassphrase(planted, passphrase) {
			t.Fatalf("the scan does not find a passphrase planted into %s, so the test above proves nothing", name)
		}
	}
	upper := strings.ToUpper(passphrase)
	if !carriesPassphrase([]byte("planted "+upper), passphrase) {
		t.Fatal("the scan does not find the passphrase in upper case")
	}
}

func carriesPassphrase(raw []byte, passphrase string) bool {
	lower := bytes.ToLower(raw)
	if bytes.Contains(lower, []byte(strings.ToLower(passphrase))) {
		return true
	}
	decoded, err := hex.DecodeString(passphrase)
	if err != nil {
		return false
	}
	return bytes.Contains(raw, decoded) || bytes.Contains(raw, []byte(strings.ToLower(passphrase[:16])))
}
