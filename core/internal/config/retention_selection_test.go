package config

import (
	"bytes"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// retention.selection (#1699, D13 in docs/EPIC-W-incremental-by-default.md):
// "overlapping", the default when the key is absent, is today's union of
// look-back windows exactly, and "additional" counts each tier's keep as
// backups beyond what the finer tiers already hold.
//
// Every policy below is decoded the way Load decodes a file, with
// KnownFields(true), so the tests read what an operator's file would get.

// selectionDecode decodes one retention block strictly and resolves it.
func selectionDecode(t *testing.T, src string) (Retention, error) {
	t.Helper()
	var r Retention
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil {
		return r, err
	}
	return r, ValidateRetention(&r)
}

// selectionMarshal renders a resolved policy back to YAML, the round trip
// every settings save takes.
func selectionMarshal(t *testing.T, r Retention) string {
	t.Helper()
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	if err := enc.Encode(r); err != nil {
		t.Fatalf("marshalling %+v: %v", r, err)
	}
	return buf.String()
}

const selectionTiers7512 = `tiers:
  - {name: daily, granularity: day, keep: 7}
  - {name: weekly, granularity: week, keep: 5}
  - {name: monthly, granularity: month, keep: 12}
`

// selectionWantRefused asserts err refuses the policy and says every one of
// the given fragments, so a refusal for some other reason does not count.
func selectionWantRefused(t *testing.T, err error, fragments ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("the policy was accepted, want a refusal mentioning %q", fragments)
	}
	for _, f := range fragments {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("the refusal does not mention %q:\n%v", f, err)
		}
	}
}

func TestSelectionAbsentMeansOverlapping(t *testing.T) {
	absent, err := selectionDecode(t, selectionTiers7512)
	if err != nil {
		t.Fatalf("a tiers chain with no selection: %v", err)
	}
	if out := selectionMarshal(t, absent); strings.Contains(out, "selection") {
		t.Errorf("an absent selection came back from a save as a key:\n%s", out)
	}

	explicit, err := selectionDecode(t, "selection: overlapping\n"+selectionTiers7512)
	if err != nil {
		t.Fatalf("selection: overlapping: %v", err)
	}
	if out := selectionMarshal(t, explicit); !strings.Contains(out, "selection: overlapping") {
		t.Errorf("an explicit overlapping selection was not kept as written:\n%s", out)
	}
	if !equalTiers(explicit.Tiers, absent.Tiers) {
		t.Errorf("selection: overlapping resolved a different chain: %+v, want %+v", explicit.Tiers, absent.Tiers)
	}
}

func equalTiers(a, b []RetentionTier) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSelectionAdditionalAcceptsATiersChain(t *testing.T) {
	r, err := selectionDecode(t, "selection: additional\n"+selectionTiers7512)
	if err != nil {
		t.Fatalf("selection: additional with a 7/5/12 tiers chain: %v", err)
	}
	out := selectionMarshal(t, r)
	if !strings.Contains(out, "selection: additional") {
		t.Errorf("the selection did not survive a save:\n%s", out)
	}
	for _, scalar := range []string{"daily_days", "weekly_months", "monthly_months", "window_unit"} {
		if strings.Contains(out, scalar) {
			t.Errorf("a save wrote %s into an additional policy:\n%s", scalar, out)
		}
	}
}

func TestSelectionAdditionalRefusesLegacyScalars(t *testing.T) {
	_, err := selectionDecode(t, "selection: additional\ndaily_days: 7\nweekly_months: 3\nmonthly_months: 12\n")
	selectionWantRefused(t, err, "retention.selection", "tiers", "weekly_months")

	// Nothing written at all would otherwise resolve to the legacy 7/3/12
	// scalars, which do not mean what additional counts.
	_, err = selectionDecode(t, "selection: additional\n")
	selectionWantRefused(t, err, "retention.selection", "tiers")
}

func TestSelectionAdditionalRefusesWindowUnit(t *testing.T) {
	_, err := selectionDecode(t, `selection: additional
tiers:
  - {name: daily, granularity: day, keep: 7}
  - {name: weekly, granularity: week, keep: 3, window_unit: month}
`)
	selectionWantRefused(t, err, "retention.tiers[1]", "window_unit", "additional")
}

func TestSelectionAdditionalRefusesCoarseBeforeFine(t *testing.T) {
	_, err := selectionDecode(t, `selection: additional
tiers:
  - {name: monthly, granularity: month, keep: 12}
  - {name: daily, granularity: day, keep: 7}
`)
	selectionWantRefused(t, err, "retention.tiers[1]", "fine to coarse")

	// Strictly: two tiers of one granularity are not fine to coarse either.
	_, err = selectionDecode(t, `selection: additional
tiers:
  - {name: daily, granularity: day, keep: 7}
  - {name: more_daily, granularity: day, keep: 7}
`)
	selectionWantRefused(t, err, "retention.tiers[1]", "fine to coarse")

	// The overlapping union never cared about order and still does not.
	if _, err := selectionDecode(t, `tiers:
  - {name: monthly, granularity: month, keep: 12}
  - {name: daily, granularity: day, keep: 7}
`); err != nil {
		t.Errorf("an overlapping chain written coarse first is refused: %v", err)
	}
}

func TestSelectionUnknownValueIsAnError(t *testing.T) {
	_, err := selectionDecode(t, "selection: union\n"+selectionTiers7512)
	selectionWantRefused(t, err, "retention.selection", `"union"`, "overlapping", "additional")
}

func TestOmittedBlockStillResolvesTo7_3_12(t *testing.T) {
	var r Retention
	if err := ValidateRetention(&r); err != nil {
		t.Fatalf("ValidateRetention on an omitted block: %v", err)
	}
	if r.DailyDays != 7 || r.WeeklyMonths != 3 || r.MonthlyMonths != 12 || len(r.Tiers) != 0 {
		t.Errorf("an omitted block resolved to %+v, want the legacy 7/3/12 scalars and no tiers", r)
	}
	if out := selectionMarshal(t, r); strings.Contains(out, "selection") {
		t.Errorf("an omitted block acquired a selection key:\n%s", out)
	}
}

func TestSelectionOnAPerSetOverride(t *testing.T) {
	decodeOverride := func(t *testing.T, src string) *Retention {
		t.Helper()
		var r Retention
		dec := yaml.NewDecoder(strings.NewReader(src))
		dec.KnownFields(true)
		if err := dec.Decode(&r); err != nil {
			t.Fatalf("decoding the override: %v", err)
		}
		return &r
	}

	cfg := validConfig()
	cfg.Sources[0].BackupSets[0].RetentionConfig = decodeOverride(t, "selection: additional\n"+selectionTiers7512)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("a per-set additional override: %v", err)
	}
	if out := selectionMarshal(t, cfg.Sources[0].BackupSets[0].Retention); !strings.Contains(out, "selection: additional") {
		t.Errorf("the resolved per-set policy lost its selection:\n%s", out)
	}

	cfg = validConfig()
	cfg.Sources[0].BackupSets[0].RetentionConfig = decodeOverride(t, "selection: additional\ndaily_days: 7\nweekly_months: 3\nmonthly_months: 12\n")
	selectionWantRefused(t, cfg.Validate(), "sources[0].backup_sets[0].retention.selection", "tiers")

	// The selection is part of what a chain means, so a set's own chain
	// does not pick up the deployment's: an override that says nothing
	// about it is overlapping, the meaning its keep numbers had before
	// selection existed.
	cfg = validConfig()
	global := decodeOverride(t, "selection: additional\n"+selectionTiers7512)
	cfg.Retention = *global
	cfg.Sources[0].BackupSets[0].RetentionConfig = decodeOverride(t, selectionTiers7512)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("an additional deployment with an overlapping set: %v", err)
	}
	if out := selectionMarshal(t, cfg.Sources[0].BackupSets[0].Retention); strings.Contains(out, "selection") {
		t.Errorf("the set's own chain inherited the deployment's selection:\n%s", out)
	}
	if out := selectionMarshal(t, cfg.Retention); !strings.Contains(out, "selection: additional") {
		t.Errorf("the deployment's selection was lost:\n%s", out)
	}
}
