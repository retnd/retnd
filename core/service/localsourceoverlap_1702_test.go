package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
)

func firstArtifactLocalPath(t *testing.T, configPath string) (string, string) {
	t.Helper()
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	for _, src := range cfg.Sources {
		for _, bs := range src.BackupSets {
			if bs.LocalPath != "" {
				return bs.LocalPath, src.Name + "/" + bs.Name
			}
		}
	}
	t.Fatalf("%s holds no set with a local_path", configPath)
	return "", ""
}

func overlapDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	return path
}

func TestALocalSourceCannotOverlapWhatThisDeploymentWrites_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc := openRestoreTestService(t)
	cfg, err := config.Load(svc.configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	stateDir := overlapDir(t, filepath.Dir(cfg.State.Database))
	configDir := filepath.Dir(svc.configPath)
	copies, owner := firstArtifactLocalPath(t, svc.configPath)
	overlapDir(t, copies)

	ownSource := overlapDir(t, filepath.Join(t.TempDir(), "photos"))
	if _, err := svc.CreateBackupSet(context.Background(), localBackupSetCreate("photos", ownSource)); err != nil {
		t.Fatalf("a local source that overlaps nothing was refused: %v", err)
	}

	link := filepath.Join(t.TempDir(), "looks-unrelated")
	if err := os.Symlink(stateDir, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	for _, tc := range []struct {
		name   string
		source string
		names  string
	}{
		{"the state directory", stateDir, "state"},
		{"a directory inside the state directory", overlapDir(t, filepath.Join(stateDir, "inside")), "state"},
		{"a symlink to the state directory", link, "state"},
		{"the configuration directory", configDir, "configuration"},
		{"another set's local_path", copies, owner},
		{"a directory inside another set's local_path", overlapDir(t, filepath.Join(copies, "inside")), owner},
		{"a directory that holds another set's local_path", filepath.Dir(copies), owner},
		{"another set's local source", ownSource, "production/photos"},
		{"a directory inside another set's local source", overlapDir(t, filepath.Join(ownSource, "inside")), "production/photos"},
		{"the same directory spelled with a trailing dot segment", filepath.Join(ownSource, "inside", ".."), "production/photos"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := os.ReadFile(svc.configPath)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			_, err = svc.CreateBackupSet(context.Background(), localBackupSetCreate("overlap", tc.source))
			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("a local source at %s was not refused as an invalid request: %v", tc.source, err)
			}
			if !strings.Contains(err.Error(), tc.names) {
				t.Errorf("the refusal does not name what it collides with (%q): %v", tc.names, err)
			}
			after, _ := os.ReadFile(svc.configPath)
			if string(after) != string(before) {
				t.Error("a refused create still changed the configuration")
			}
		})
	}
}

func TestALocalArtifactSetCannotCopyIntoItsOwnSource_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc := openRestoreTestService(t)
	source := overlapDir(t, filepath.Join(t.TempDir(), "dumps"))

	_, err := svc.CreateBackupSet(context.Background(), CreateBackupSetRequest{
		SourceName:          "production",
		Name:                "dumps",
		RemoteType:          "local",
		RemotePath:          source,
		LocalPath:           filepath.Join(source, "copies"),
		CompletionStrategy:  "rename",
		Engine:              "artifact",
		SkipConnectionCheck: true,
	})
	if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "local_path") {
		t.Fatalf("an artifact set copying into its own local source was not refused naming local_path: %v", err)
	}
}

func TestTheFirstConfigurationRefusesALocalSourceOverTheStateDirectory_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	dir := t.TempDir()
	stateDir := overlapDir(t, filepath.Join(dir, "state"))
	fr, err := NewFirstRun(FirstRunDefaults{ConfigPath: filepath.Join(dir, "config", "config.yaml"), StateDatabase: filepath.Join(stateDir, "state.db")})
	if err != nil {
		t.Fatalf("NewFirstRun: %v", err)
	}
	_, err = fr.CreateInitialConfig(context.Background(), CreateBackupSetRequest{
		SourceName:          "production",
		Name:                "dumps",
		RemoteType:          "local",
		RemotePath:          stateDir,
		LocalPath:           filepath.Join(dir, "copies"),
		CompletionStrategy:  "rename",
		Engine:              "artifact",
		SkipConnectionCheck: true,
	})
	if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "state") {
		t.Fatalf("the first configuration took a local source over its own state directory: %v", err)
	}
}
