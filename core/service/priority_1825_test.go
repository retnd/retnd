package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestIssue1825_PriorityResolvesToDriveLifeAndPatchesGloballyAndPerSet(t *testing.T) {
	ctx := context.Background()
	svc, configPath := openAssuranceService(t, "")

	got, err := svc.AssuranceSettings(ctx)
	if err != nil || got.Policy.Priority != "drive_life" {
		t.Fatalf("default = %q (%v), want drive_life", got.Policy.Priority, err)
	}

	if _, err := svc.UpdateAssuranceSettings(ctx, UpdateAssuranceSettingsRequest{Priority: ptr("integrity")}); err != nil {
		t.Fatalf("global integrity: %v", err)
	}
	inheriting, err := svc.BackupSetAssurance(ctx, inheritingSet)
	if err != nil || inheriting.Policy.Priority != "integrity" || inheriting.Override {
		t.Errorf("the inheriting set = %+v (%v): a global change reaches it without a restart", inheriting, err)
	}
	if raw, _ := os.ReadFile(configPath); !strings.Contains(string(raw), "priority: integrity") {
		t.Errorf("not persisted:\n%s", raw)
	}

	pinned, err := svc.UpdateBackupSetAssurance(ctx, inheritingSet, UpdateBackupSetAssuranceRequest{Priority: ptr("drive_life")})
	if err != nil || !pinned.Override || pinned.Policy.Priority != "drive_life" {
		t.Errorf("per-set drive_life = %+v (%v)", pinned, err)
	}
	if global, _ := svc.AssuranceSettings(ctx); global.Policy.Priority != "integrity" {
		t.Errorf("a per-set choice moved the global one to %q", global.Policy.Priority)
	}

	cleared, err := svc.UpdateBackupSetAssurance(ctx, inheritingSet, UpdateBackupSetAssuranceRequest{Priority: ptr("")})
	if err != nil || cleared.Policy.Priority != "integrity" || cleared.Override {
		t.Errorf("after clearing = %+v (%v), want the set to follow the global integrity again", cleared, err)
	}
}

func TestIssue1825_ClearingTheGlobalPriorityWritesNothingBack(t *testing.T) {
	ctx := context.Background()
	svc, configPath := openAssuranceService(t, "")
	before, _ := os.ReadFile(configPath)
	if _, err := svc.UpdateAssuranceSettings(ctx, UpdateAssuranceSettingsRequest{Priority: ptr("integrity")}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateAssuranceSettings(ctx, UpdateAssuranceSettingsRequest{Priority: ptr("")}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(configPath); strings.Contains(string(after), "priority") {
		t.Errorf("a cleared priority is still in the file (before had none: %v):\n%s", !strings.Contains(string(before), "priority"), after)
	}
}

func TestIssue1825_AnyOtherPriorityIsRefusedAndTheFileIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	svc, configPath := openAssuranceService(t, "")
	before, _ := os.ReadFile(configPath)
	if _, err := svc.UpdateAssuranceSettings(ctx, UpdateAssuranceSettingsRequest{Priority: ptr("paranoid")}); !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "priority") {
		t.Errorf("global err = %v", err)
	}
	if _, err := svc.UpdateBackupSetAssurance(ctx, inheritingSet, UpdateBackupSetAssuranceRequest{Priority: ptr("paranoid")}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("set err = %v", err)
	}
	if after, _ := os.ReadFile(configPath); string(before) != string(after) {
		t.Error("a refused patch changed the file")
	}
}

func TestIssue1825_AnExistingInstallWithAnAssuranceBlockStaysOnDriveLife(t *testing.T) {
	svc, _ := openAssuranceService(t, "assurance:\n  scrub:\n    cadence: 48h\n")
	got, err := svc.AssuranceSettings(context.Background())
	if err != nil || got.Policy.Priority != "drive_life" {
		t.Errorf("priority = %q (%v), want drive_life", got.Policy.Priority, err)
	}
	set, err := svc.BackupSetAssurance(context.Background(), inheritingSet)
	if err != nil || set.Policy.Priority != "drive_life" {
		t.Errorf("set priority = %q (%v), want drive_life", set.Policy.Priority, err)
	}
}
