package service

// Issue #1699: retention.selection has to survive every path a policy
// takes between the file and a form, and the preview has to say which
// backup holds which slot.
//
// The first three are the round trips. A per-set override is read as a
// RetentionOverride and written back whole, so a field that boundary
// cannot carry is a field a plain "change one keep and save" deletes from
// the operator's file, and an additional chain then silently becomes an
// overlapping one with the same numbers. That decides deletes, so it is
// held at the file, not at the struct.
//
// The rest are the reads. A form can only show and send back what the
// wire reports, and a preview under additional is only useful when it
// names the slots and the backup that took a released one's slot.

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
)

// additionalOverride is a per-set retention block under the set in
// writeTestConfigFileWithRetention's fixture, indented to sit inside it.
const additionalOverride = "" +
	"        retention:\n" +
	"          selection: additional\n" +
	"          tiers:\n" +
	"            - {name: daily, granularity: day, keep: 7}\n" +
	"            - {name: weekly, granularity: week, keep: 5}\n" +
	"            - {name: monthly, granularity: month, keep: 12}\n"

// additionalDeployment is the deployment's own block under additional.
const additionalDeployment = "" +
	"retention:\n" +
	"  selection: additional\n" +
	"  tiers:\n" +
	"    - {name: daily, granularity: day, keep: 7}\n" +
	"    - {name: weekly, granularity: week, keep: 5}\n" +
	"    - {name: monthly, granularity: month, keep: 12}\n"

func openSelectionTestService(t *testing.T, retentionBlock string) (*BackupService, string) {
	t.Helper()
	configPath := writeTestConfigFileWithRetention(t, retentionBlock)
	svc, cleanup, err := Open(context.Background(), configPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = cleanup() })
	return svc, configPath
}

// fileSelections reads the configuration file back and reports the
// deployment's selection and the one set's own, as written.
func fileSelections(t *testing.T, configPath string) (deployment, set string) {
	t.Helper()
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(cfg.Sources) != 1 || len(cfg.Sources[0].BackupSets) != 1 {
		t.Fatalf("the fixture changed shape: %+v", cfg.Sources)
	}
	if r := cfg.Sources[0].BackupSets[0].RetentionConfig; r != nil {
		set = r.Selection
	}
	return cfg.Retention.Selection, set
}

func asJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	return m
}

// TestSetBackupSetRetention_SavingWhatWasReadKeepsSelectionAdditional_1699
// is the form round trip: read the set's override, change nothing, save
// it. The file must still say additional.
func TestSetBackupSetRetention_SavingWhatWasReadKeepsSelectionAdditional_1699(t *testing.T) {
	svc, configPath := openSelectionTestService(t, additionalOverride)
	ctx := context.Background()

	got, err := svc.BackupSetRetention(ctx, theSet)
	if err != nil {
		t.Fatalf("BackupSetRetention: %v", err)
	}
	if got.Override == nil {
		t.Fatal("the fixture's set override was not read")
	}
	if _, err := svc.SetBackupSetRetention(ctx, theSet, *got.Override); err != nil {
		t.Fatalf("SetBackupSetRetention: %v", err)
	}
	if _, set := fileSelections(t, configPath); set != config.RetentionSelectionAdditional {
		t.Fatalf("after saving the override it was read as, the set's selection in the file is %q, want %q: the save turned a 24-fallback chain into an overlapping one with the same numbers",
			set, config.RetentionSelectionAdditional)
	}
}

// TestSetBackupSetRetention_APolicyFileKeepsSelection_1699 is the CLI's
// --policy-file path, which parses a retention block into a
// RetentionOverride before it is written.
func TestSetBackupSetRetention_APolicyFileKeepsSelection_1699(t *testing.T) {
	svc, configPath := openSelectionTestService(t, "")
	o, err := ParseRetentionOverride([]byte("selection: additional\n" +
		"tiers:\n" +
		"  - {name: daily, granularity: day, keep: 7}\n" +
		"  - {name: weekly, granularity: week, keep: 5}\n"))
	if err != nil {
		t.Fatalf("ParseRetentionOverride: %v", err)
	}
	if _, err := svc.SetBackupSetRetention(context.Background(), theSet, o); err != nil {
		t.Fatalf("SetBackupSetRetention: %v", err)
	}
	if _, set := fileSelections(t, configPath); set != config.RetentionSelectionAdditional {
		t.Fatalf("a policy file saying selection: additional was written as %q", set)
	}
}

// TestUpdateSettings_ATierEditKeepsTheDeploymentsSelection_1699 is the
// deployment-wide save: a chain sent without a selection replaces the
// chain and leaves the selection alone.
func TestUpdateSettings_ATierEditKeepsTheDeploymentsSelection_1699(t *testing.T) {
	svc, configPath := openSelectionTestService(t, additionalDeployment)
	_, err := svc.UpdateSettings(context.Background(), UpdateSettingsRequest{Retention: &RetentionUpdate{Tiers: []RetentionTier{
		{Name: "daily", Granularity: config.GranularityDay, Keep: 6},
		{Name: "weekly", Granularity: config.GranularityWeek, Keep: 5},
		{Name: "monthly", Granularity: config.GranularityMonth, Keep: 12},
	}}})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if deployment, _ := fileSelections(t, configPath); deployment != config.RetentionSelectionAdditional {
		t.Fatalf("after a tier edit the deployment's selection is %q, want %q", deployment, config.RetentionSelectionAdditional)
	}
}

// TestSettingsWire_ReportsTheSelectionAndItsLegalValues_1699 is what a
// form needs to show the mode and offer the other one.
func TestSettingsWire_ReportsTheSelectionAndItsLegalValues_1699(t *testing.T) {
	svc, _ := openSelectionTestService(t, additionalDeployment)
	s, err := svc.Settings(context.Background())
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	m := asJSONMap(t, SettingsReadWire(s, false))
	retention, _ := m["retention"].(map[string]any)
	if retention["selection"] != config.RetentionSelectionAdditional {
		t.Errorf("settings.retention.selection = %v, want %q", retention["selection"], config.RetentionSelectionAdditional)
	}
	schema, _ := m["schema"].(map[string]any)
	rs, _ := schema["retention"].(map[string]any)
	if got := fmt.Sprint(rs["selections"]); got != "[overlapping additional]" {
		t.Errorf("schema.retention.selections = %s, want [overlapping additional]", got)
	}
	if rs["recommended_selection"] != config.RetentionSelectionAdditional {
		t.Errorf("schema.retention.recommended_selection = %v, want additional", rs["recommended_selection"])
	}
	if tiers, _ := rs["recommended_tiers"].([]any); len(tiers) != 3 {
		t.Errorf("schema.retention.recommended_tiers = %v, want the 7/5/12 chain", rs["recommended_tiers"])
	}
}

// TestBackupSetRetentionWire_TheOverrideCarriesItsSelection_1699 is the
// per-set read a form pre-fills from.
func TestBackupSetRetentionWire_TheOverrideCarriesItsSelection_1699(t *testing.T) {
	svc, _ := openSelectionTestService(t, additionalOverride)
	got, err := svc.BackupSetRetention(context.Background(), theSet)
	if err != nil {
		t.Fatalf("BackupSetRetention: %v", err)
	}
	m := asJSONMap(t, BackupSetRetentionWire(got))
	override, _ := m["override"].(map[string]any)
	if override["selection"] != config.RetentionSelectionAdditional {
		t.Errorf("override.selection = %v, want %q", override["selection"], config.RetentionSelectionAdditional)
	}
	effective, _ := m["effective"].(map[string]any)
	if effective["selection"] != config.RetentionSelectionAdditional {
		t.Errorf("effective.selection = %v, want %q", effective["selection"], config.RetentionSelectionAdditional)
	}
	deployment, _ := m["deployment"].(map[string]any)
	if deployment["selection"] != config.RetentionSelectionOverlapping {
		t.Errorf("deployment.selection = %v, want %q: absent means overlapping", deployment["selection"], config.RetentionSelectionOverlapping)
	}
}

// TestPreviewRetention_UnderAdditionalNamesEachTiersSlots_1699 seeds one
// backup a day from 2026-08-01 to 2026-08-20 (a Thursday) under daily 2,
// weekly 1, monthly 1. Daily holds the 20th and the 19th. The week of the
// 17th is already daily's, so weekly's one slot is the week of the 10th,
// whose newest is Sunday the 16th. August's newest is the 20th, already
// daily's, and there is no July, so monthly's slot is empty. The 15th is
// released, and the backup that took its slot is the 16th.
func TestPreviewRetention_UnderAdditionalNamesEachTiersSlots_1699(t *testing.T) {
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()

	for day := 1; day <= 20; day++ {
		at := time.Date(2026, 8, day, 12, 0, 0, 0, time.UTC)
		seedCompleteArtifact(t, ctx, journal, bs, fmt.Sprintf("b-%02d.dump", day), at, "payload")
	}
	pinClock(t, time.Date(2026, 8, 20, 18, 0, 0, 0, time.UTC))

	off := false
	ret := config.Retention{
		Timezone:     "UTC",
		WeekStartsOn: "monday",
		Selection:    config.RetentionSelectionAdditional,
		Tiers: []config.RetentionTier{
			{Name: "daily", Granularity: config.GranularityDay, Keep: 2},
			{Name: "weekly", Granularity: config.GranularityWeek, Keep: 1},
			{Name: "monthly", Granularity: config.GranularityMonth, Keep: 1},
		},
		ProtectLastKnownGood: &off,
	}
	svc := New(retentionTestConfig(bs, ret), journal, nil, nil)

	plan, err := svc.PreviewRetention(ctx, bs.ID.Source, bs.ID.Set)
	if err != nil {
		t.Fatalf("PreviewRetention: %v", err)
	}
	if plan.KeepCount != 3 || plan.DeleteCount != 17 {
		t.Fatalf("keep %d delete %d, want 3 and 17", plan.KeepCount, plan.DeleteCount)
	}

	m := asJSONMap(t, RetentionPlanWire(plan))
	retention, _ := m["retention"].(map[string]any)
	if retention["selection"] != config.RetentionSelectionAdditional {
		t.Errorf("plan.retention.selection = %v, want additional", retention["selection"])
	}

	slots, _ := m["slots"].([]any)
	if len(slots) != 3 {
		t.Fatalf("plan.slots = %v, want one entry per tier", m["slots"])
	}
	want := []struct {
		tier    string
		backups []string // "" is an empty slot
		buckets []string
	}{
		{"DAILY", []string{"b-20.dump", "b-19.dump"}, []string{"2026-08-20", "2026-08-19"}},
		{"WEEKLY", []string{"b-16.dump"}, []string{"2026-08-10"}},
		{"MONTHLY", []string{""}, []string{""}},
	}
	for i, w := range want {
		tier, _ := slots[i].(map[string]any)
		if tier["tier"] != w.tier {
			t.Errorf("slots[%d].tier = %v, want %s", i, tier["tier"], w.tier)
		}
		rows, _ := tier["slots"].([]any)
		if len(rows) != len(w.backups) {
			t.Errorf("slots[%d] (%s) has %d rows, want %d: %v", i, w.tier, len(rows), len(w.backups), rows)
			continue
		}
		for j, row := range rows {
			r, _ := row.(map[string]any)
			if r["slot"] != float64(j+1) {
				t.Errorf("%s row %d slot = %v, want %d", w.tier, j, r["slot"], j+1)
			}
			backup, _ := r["backup"].(string)
			bucket, _ := r["bucket"].(string)
			if backup != w.backups[j] || bucket != w.buckets[j] {
				t.Errorf("%s slot %d = backup %q bucket %q, want %q %q", w.tier, j+1, backup, bucket, w.backups[j], w.buckets[j])
			}
		}
	}

	verdicts, _ := m["verdicts"].([]any)
	found := false
	for _, v := range verdicts {
		row, _ := v.(map[string]any)
		if row["artifact"] != "b-15.dump" {
			continue
		}
		found = true
		if row["action"] != "DELETE" {
			t.Errorf("b-15.dump action = %v, want DELETE", row["action"])
		}
		if row["displaced_by"] != "b-16.dump" {
			t.Errorf("b-15.dump displaced_by = %v, want b-16.dump, the backup that took its weekly slot", row["displaced_by"])
		}
	}
	if !found {
		t.Fatal("no verdict for b-15.dump")
	}
}

// TestPreviewRetention_OverlappingCarriesNoSlots_1699 is the other half:
// an absent selection decides and reports exactly as before.
func TestPreviewRetention_OverlappingCarriesNoSlots_1699(t *testing.T) {
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()
	seedCompleteArtifact(t, ctx, journal, bs, "backup.dump", time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC), "payload")

	svc := New(retentionTestConfig(bs, retentionTodayOnlyChain()), journal, nil, nil)
	plan, err := svc.PreviewRetention(ctx, bs.ID.Source, bs.ID.Set)
	if err != nil {
		t.Fatalf("PreviewRetention: %v", err)
	}
	m := asJSONMap(t, RetentionPlanWire(plan))
	if _, ok := m["slots"]; ok {
		t.Errorf("an overlapping plan carries slots: %v", m["slots"])
	}
	for _, v := range m["verdicts"].([]any) {
		if _, ok := v.(map[string]any)["displaced_by"]; ok {
			t.Errorf("an overlapping verdict names displaced_by: %v", v)
		}
	}
}
