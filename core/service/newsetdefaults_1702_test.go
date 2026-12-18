package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
)

func storedConfigSet(t *testing.T, configPath, source, name string) config.BackupSet {
	t.Helper()
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	for _, src := range cfg.Sources {
		if src.Name != source {
			continue
		}
		for _, bs := range src.BackupSets {
			if bs.Name == name {
				return bs
			}
		}
	}
	t.Fatalf("%s holds no backup set %s/%s", configPath, source, name)
	return config.BackupSet{}
}

func localBackupSetCreate(name string, remotePath string) CreateBackupSetRequest {
	return CreateBackupSetRequest{
		SourceName:          "production",
		Name:                name,
		RemoteType:          "local",
		RemotePath:          remotePath,
		RepositoryDomain:    "production",
		SkipConnectionCheck: true,
	}
}

func TestAWriteToA081ConfigNeverWritesTheNewDefaultsIntoIt_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc, configPath := openTestService(t)

	if _, err := svc.UpdateSettings(context.Background(), UpdateSettingsRequest{Service: &ServiceUpdate{PollInterval: new(30 * time.Minute)}}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if _, err := svc.UpdateBackupSet(context.Background(), "production/postgres-primary", UpdateBackupSetRequest{StaleAfter: new(48 * time.Hour)}); err != nil {
		t.Fatalf("UpdateBackupSet: %v", err)
	}

	written, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(written), "stale_after: 48h0m0s") || !strings.Contains(string(written), "poll_interval: 30m0s") {
		t.Fatalf("the two writes did not reach the file, so nothing below checked a rewrite:\n%s", written)
	}
	for _, key := range []string{"incremental_engine", "engine:", "verification_", "source_consistency", "repository_domain"} {
		if strings.Contains(string(written), key) {
			t.Errorf("a settings save and a set update on a 0.8.1 configuration wrote %q into it, so the file no longer says what its operator wrote:\n%s", key, written)
		}
	}
	if set := storedConfigSet(t, configPath, "production", "postgres-primary"); set.EngineConfig != "" {
		t.Errorf("the existing set came back with engine %q written in", set.EngineConfig)
	}
}

func TestACreateTellsALeftOutCadenceFromAZeroOne_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc := openRestoreTestService(t)
	configPath := svc.configPath

	if _, err := svc.CreateBackupSet(context.Background(), localBackupSetCreate("left-out", t.TempDir())); err != nil {
		t.Fatalf("CreateBackupSet with every cadence left out: %v", err)
	}
	zeroed := localBackupSetCreate("zeroed", t.TempDir())
	zeroed.VerificationFullEvery = new(time.Duration(0))
	zeroed.VerificationRestoreDrillEvery = new(time.Duration(0))
	if _, err := svc.CreateBackupSet(context.Background(), zeroed); err != nil {
		t.Fatalf("CreateBackupSet with both cadences at 0: %v", err)
	}

	leftOut := storedConfigSet(t, configPath, "production", "left-out")
	if leftOut.EngineConfig != "kopia" || leftOut.VerificationLevelConfig != "content_sample" || leftOut.VerificationSamplePercentConfig != 5 ||
		leftOut.VerificationFullEvery.Duration() != 7*24*time.Hour || leftOut.VerificationRestoreDrillEvery.Duration() != 30*24*time.Hour {
		t.Errorf("a local create that left the budget out was stored as engine=%q level=%q sample=%d full=%s drill=%s, want kopia, content_sample, 5, 168h, 720h",
			leftOut.EngineConfig, leftOut.VerificationLevelConfig, leftOut.VerificationSamplePercentConfig, leftOut.VerificationFullEvery, leftOut.VerificationRestoreDrillEvery)
	}
	zero := storedConfigSet(t, configPath, "production", "zeroed")
	if zero.VerificationFullEvery != 0 || zero.VerificationRestoreDrillEvery != 0 {
		t.Errorf("a create that sent 0 for both cadences was stored with full=%s drill=%s, so 0 no longer means never", zero.VerificationFullEvery, zero.VerificationRestoreDrillEvery)
	}
}

func TestTheLocalWriteProbeLeavesTheSourceAsItFoundIt_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	if os.Geteuid() == 0 {
		t.Skip("root can write a directory whose mode says it cannot")
	}
	svc := openRestoreTestService(t)

	writable := t.TempDir()
	if err := os.WriteFile(filepath.Join(writable, "keep.dump"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	req := CreateBackupSetRequest{
		SourceName:         "production",
		Name:               "deletes-from-source",
		RemoteType:         "local",
		RemotePath:         writable,
		LocalPath:          t.TempDir(),
		Include:            []string{"*.dump"},
		CompletionStrategy: "rename",
		Engine:             "artifact",
	}
	if _, err := svc.CreateBackupSet(context.Background(), req); err != nil {
		t.Fatalf("CreateBackupSet on a writable local source: %v", err)
	}
	entries, err := os.ReadDir(writable)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "keep.dump" {
		t.Errorf("the write probe left the source holding %v, want only keep.dump", entries)
	}

	readOnly := t.TempDir()
	if err := os.Chmod(readOnly, 0o555); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })
	req.Name = "cannot-delete"
	req.RemotePath = readOnly
	req.LocalPath = t.TempDir()
	if _, err := svc.CreateBackupSet(context.Background(), req); !errors.Is(err, ErrSourceNotWritable) {
		t.Errorf("a delete-from-source set on a directory this process cannot write = %v, want ErrSourceNotWritable", err)
	}

	req.Name = "relative"
	req.RemotePath = "relative/dir"
	if _, err := svc.CreateBackupSet(context.Background(), req); !errors.Is(err, ErrConnectionNotProven) {
		t.Errorf("a local source named by a relative path = %v, want ErrConnectionNotProven", err)
	}
}
