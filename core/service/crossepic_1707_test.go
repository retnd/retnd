package service

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
)

func TestARequiredPolicyOnASetCreatedOnTheDefaultsIsSatisfiedByTheRepository_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc := openRestoreTestService(t)
	configPath := svc.configPath
	if _, err := svc.CreateBackupSet(context.Background(), localBackupSetCreate("photos-on-the-defaults", t.TempDir())); err != nil {
		t.Fatalf("CreateBackupSet on the defaults: %v", err)
	}
	stored := storedConfigSet(t, configPath, "production", "photos-on-the-defaults")
	if stored.EngineConfig != string(model.EngineKopia) {
		t.Fatalf("a create with no engine for a local source stored engine %q, so this pin is not about the default it means to pin", stored.EngineConfig)
	}
	stored.Engine = model.EngineKopia
	stored.RetainedCopyEncryption = requiredPolicy()
	if got := setPolicyOf("production", stored, nil); got.SatisfiedBy != SatisfiedByRepository {
		t.Errorf("a set the defaults made incremental reads SatisfiedBy = %q under a required policy, want %q", got.SatisfiedBy, SatisfiedByRepository)
	}
}
