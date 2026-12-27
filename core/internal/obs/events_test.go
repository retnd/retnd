package obs

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

// This file is where the event vocabulary stops being a set of Go
// identifiers and starts being an API.
//
// Each name is pinned against a literal typed out again here rather than
// against the constant itself. That reads like duplication and is the whole
// point: a table comparing EventStartup to EventStartup passes whatever
// either one becomes, and the thing at risk is the string a dashboard
// query, an alert rule or a jq filter matches on, none of which lives in
// this repository to break loudly.
//
// The per-event tests then cover the two things a downstream reader depends
// on past the name, which are the severity a line arrives at and the
// attributes it always carries. Severity gets asserted even where the
// method name makes it look obvious, because an alert rule keyed on level
// is exactly as brittle as one keyed on the event field, and nothing
// outside this package would notice either one moving.

// eventNameCases is the pinned table, package-level so the coverage test in
// schema_test.go can hold it against the constants events.go declares.
var eventNameCases = []struct {
	name string
	got  string
	want string
}{
	{"EventStartup", EventStartup, "startup"},
	{"EventRcloneVersion", EventRcloneVersion, "rclone_version"},
	{"EventCycleStart", EventCycleStart, "cycle_start"},
	{"EventCycleEnd", EventCycleEnd, "cycle_end"},
	{"EventDiscovery", EventDiscovery, "discovery"},
	{"EventLifecycleTransition", EventLifecycleTransition, "lifecycle_transition"},
	{"EventTransferStats", EventTransferStats, "transfer_stats"},
	{"EventHash", EventHash, "hash"},
	{"EventValidation", EventValidation, "validation"},
	{"EventCommit", EventCommit, "commit"},
	{"EventRemoteDelete", EventRemoteDelete, "remote_delete"},
	{"EventReconciliation", EventReconciliation, "reconciliation"},
	{"EventArtifactRetired", EventArtifactRetired, "artifact_retired"},
	{"EventArtifactUnretired", EventArtifactUnretired, "artifact_unretired"},
	{"EventOwnCopyMovedAside", EventOwnCopyMovedAside, "own_copy_moved_aside"},
	{"EventRetention", EventRetention, "retention"},
	{"EventRetentionHold", EventRetentionHold, "retention_hold"},
	{"EventSnapshotRetentionApply", EventSnapshotRetentionApply, "snapshot_retention_apply"},
	{"EventSnapshotRestorePointUnfinished", EventSnapshotRestorePointUnfinished, "snapshot_restore_point_unfinished"},
	{"EventSnapshotMemoryWarning", EventSnapshotMemoryWarning, "snapshot_memory_warning"},
	{"EventRepositoryMaintenance", EventRepositoryMaintenance, "repository_maintenance"},
	{"EventRetry", EventRetry, "retry"},
	{"EventCycleOverran", EventCycleOverran, "cycle_overran"},
	{"EventStaleBackup", EventStaleBackup, "stale_backup"},
	{"EventDiskPressure", EventDiskPressure, "disk_pressure"},
	{"EventAlert", EventAlert, "alert"},
	{"EventAlertDestination", EventAlertDestination, "alert_destination"},
	{"EventAPIAction", EventAPIAction, "api_action"},
	{"EventAgentAction", EventAgentAction, "agent_action"},
	{"EventWorkflowRunStart", EventWorkflowRunStart, "workflow_run_start"},
	{"EventWorkflowRunEnd", EventWorkflowRunEnd, "workflow_run_end"},
	{"EventWorkflowStepStart", EventWorkflowStepStart, "workflow_step_start"},
	{"EventWorkflowStepEnd", EventWorkflowStepEnd, "workflow_step_end"},
	{"EventWorkflowBypassed", EventWorkflowBypassed, "workflow_bypassed"},
	{"EventScrubPass", EventScrubPass, "scrub_pass"},
	{"EventScrubStart", EventScrubStart, "scrub_start"},
	{"EventScrubFailure", EventScrubFailure, "scrub_failure"},
	{"EventRecoveryTest", EventRecoveryTest, "recovery_test"},
	{"EventScrubUnknownObject", EventScrubUnknownObject, "scrub_unknown_object"},
	{"EventScrubUnlisted", EventScrubUnlisted, "scrub_unlisted"},
	{"EventScrubBudgetShort", EventScrubBudgetShort, "scrub_budget_short"},
	{"EventError", EventError, "error"},
	{"EventActivityPruneDeferred", EventActivityPruneDeferred, "activity_prune_deferred"},
	{"EventJournalSlowHold", EventJournalSlowHold, "journal_slow_hold"},
	{"EventKeyCreated", EventKeyCreated, "key_created"},
	{"EventKeyRotated", EventKeyRotated, "key_rotated"},
	{"EventKeyBundleExported", EventKeyBundleExported, "key_bundle_exported"},
	{"EventKeyBundleConfirmed", EventKeyBundleConfirmed, "key_bundle_confirmed"},
	{"EventKeyRetired", EventKeyRetired, "key_retired"},
	{"EventKeySuperseded", EventKeySuperseded, "key_superseded"},
	{"EventEncryptionDefaultSuiteChanged", EventEncryptionDefaultSuiteChanged, "encryption_default_suite_changed"},
	{"EventCopyEncrypting", EventCopyEncrypting, "copy_encrypting"},
	{"EventCopyUploadingEncrypted", EventCopyUploadingEncrypted, "copy_uploading_encrypted"},
	{"EventCopyVerifyingStored", EventCopyVerifyingStored, "copy_verifying_stored"},
	{"EventCopyDecryptVerifying", EventCopyDecryptVerifying, "copy_decrypt_verifying"},
	{"EventSnapshotPhase", EventSnapshotPhase, "snapshot_phase"},
	{"EventSnapshotStats", EventSnapshotStats, "snapshot_stats"},
}

// TestEventNamesAreStable pins every event constant's literal string
// against a value hardcoded independently, right here, rather than against
// itself. If a future edit to events.go changes what EventLifecycleTransition
// equals, this is the test that turns that into a compile-time-adjacent
// failure instead of a silent break for whatever downstream is parsing the
// "event" field. Do not "simplify" this table to compare a constant against
// itself; that would stop testing anything.
func TestEventNamesAreStable(t *testing.T) {
	cases := eventNameCases
	seen := make(map[string]string, len(cases))
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q (this is a breaking change for any log consumer; see events.go's package doc)", c.name, c.got, c.want)
		}
		if owner, dup := seen[c.got]; dup {
			t.Errorf("%s and %s share the same event value %q; every event needs a distinct name", c.name, owner, c.got)
		}
		seen[c.got] = c.name
	}
}

func newRecorder(t *testing.T) (*Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	return New(&buf, LevelDebug), &buf
}

func TestStartupEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Startup(context.Background(), "1.2.3", "deadbeef", "go1.27")

	lines := decodeLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1", len(lines))
	}
	got := lines[0]
	if got["event"] != EventStartup {
		t.Errorf("event = %v, want %q", got["event"], EventStartup)
	}
	for k, want := range map[string]string{"version": "1.2.3", "commit": "deadbeef", "go_version": "go1.27"} {
		if got[k] != want {
			t.Errorf("%s = %v, want %q", k, got[k], want)
		}
	}
}

func TestRcloneVersionEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.RcloneVersion(context.Background(), "v1.75.0")

	lines := decodeLines(t, buf)
	if lines[0]["event"] != EventRcloneVersion || lines[0]["rclone_version"] != "v1.75.0" {
		t.Errorf("got %#v", lines[0])
	}
}

func TestCycleStartEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.CycleStart(context.Background(), "cycle-42")

	lines := decodeLines(t, buf)
	if lines[0]["event"] != EventCycleStart || lines[0]["cycle_id"] != "cycle-42" {
		t.Errorf("got %#v", lines[0])
	}
	if lines[0]["level"] != "INFO" {
		t.Errorf("level = %v, want INFO", lines[0]["level"])
	}
}

func TestCycleEndEventSuccess(t *testing.T) {
	l, buf := newRecorder(t)
	l.CycleEnd(context.Background(), "cycle-42", 3*time.Second, nil, nil)

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventCycleEnd {
		t.Errorf("event = %v, want %q", got["event"], EventCycleEnd)
	}
	if got["level"] != "INFO" {
		t.Errorf("a successful cycle end should log at INFO, got %v", got["level"])
	}
	if _, hasErr := got["error"]; hasErr {
		t.Errorf("a successful cycle end should carry no error field, got %v", got["error"])
	}
}

func TestCycleEnd_CarriesBytesReadByOp(t *testing.T) {
	l, buf := newRecorder(t)
	l.CycleEnd(context.Background(), "cycle-42", time.Second, map[string]int64{"reconcile": 678, "scrub": 40}, nil)

	got := decodeLines(t, buf)[0]
	bytesRead, ok := got["bytes_read"].(map[string]any)
	if !ok {
		t.Fatalf("cycle_end has no bytes_read group: %#v", got)
	}
	if bytesRead["reconcile"] != float64(678) || bytesRead["scrub"] != float64(40) {
		t.Errorf("bytes_read = %#v", bytesRead)
	}
}

func TestCycleEnd_OmitsBytesReadWhenNothingWasRead(t *testing.T) {
	l, buf := newRecorder(t)
	l.CycleEnd(context.Background(), "cycle-42", time.Second, nil, nil)

	if _, has := decodeLines(t, buf)[0]["bytes_read"]; has {
		t.Error("bytes_read present although nothing was read")
	}
}

func TestCycleEndEventFailure(t *testing.T) {
	l, buf := newRecorder(t)
	l.CycleEnd(context.Background(), "cycle-42", time.Second, nil, errors.New("discovery blew up"))

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["level"] != "ERROR" {
		t.Errorf("a failed cycle end should log at ERROR, got %v", got["level"])
	}
	if got["error"] != "discovery blew up" {
		t.Errorf("error = %v, want %q", got["error"], "discovery blew up")
	}
}

func TestDiscoveryEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Discovery(context.Background(), "prod/postgres", 3, 1, 2, 0, 1, 0)

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventDiscovery {
		t.Errorf("event = %v, want %q", got["event"], EventDiscovery)
	}
	for k, want := range map[string]float64{
		"discovered":    3,
		"already_known": 1,
		"pending":       2,
		"rejected":      0,
		"conflicts":     1,
		"errored":       0,
	} {
		if got[k] != want {
			t.Errorf("%s = %v, want %v", k, got[k], want)
		}
	}
}

func TestLifecycleTransitionEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.LifecycleTransition(context.Background(), "prod/postgres/backup.dump", "VERIFIED", "COMMITTING", "", false)

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventLifecycleTransition {
		t.Errorf("event = %v, want %q", got["event"], EventLifecycleTransition)
	}
	if got["from"] != "VERIFIED" || got["to"] != "COMMITTING" {
		t.Errorf("from/to = %v/%v", got["from"], got["to"])
	}
	if _, has := got["detail"]; has {
		t.Errorf("empty detail should be omitted, got %v", got["detail"])
	}

	buf.Reset()
	l.LifecycleTransition(context.Background(), "prod/postgres/backup.dump", "VERIFYING", "FAILED", "hash mismatch", true)
	lines = decodeLines(t, buf)
	if lines[0]["detail"] != "hash mismatch" {
		t.Errorf("detail = %v, want %q", lines[0]["detail"], "hash mismatch")
	}
}

func TestTransferStatsEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.TransferStats(context.Background(), "prod/postgres/backup.dump", 12345, 2*time.Second, true)

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventTransferStats {
		t.Errorf("event = %v, want %q", got["event"], EventTransferStats)
	}
	if got["bytes_transferred"] != float64(12345) {
		t.Errorf("bytes_transferred = %v, want 12345", got["bytes_transferred"])
	}
	if got["checksummed"] != true {
		t.Errorf("checksummed = %v, want true", got["checksummed"])
	}
}

func TestHashEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Hash(context.Background(), "prod/postgres/backup.dump", "sha256", "deadbeef")

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventHash || got["alg"] != "sha256" || got["hash"] != "deadbeef" {
		t.Errorf("got %#v", got)
	}
}

func TestValidationEventPassed(t *testing.T) {
	l, buf := newRecorder(t)
	l.Validation(context.Background(), "prod/postgres/backup.dump", true, "")

	lines := decodeLines(t, buf)
	if lines[0]["level"] != "INFO" {
		t.Errorf("a passing validation should log at INFO, got %v", lines[0]["level"])
	}
}

func TestValidationEventFailed(t *testing.T) {
	l, buf := newRecorder(t)
	l.Validation(context.Background(), "prod/postgres/backup.dump", false, "pg_restore --list failed")

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["level"] != "WARN" {
		t.Errorf("a failing validation should log at WARN, got %v", got["level"])
	}
	if got["detail"] != "pg_restore --list failed" {
		t.Errorf("detail = %v", got["detail"])
	}
}

func TestCommitEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Commit(context.Background(), "prod/postgres/backup.dump", "/data/backups/backup.dump")

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventCommit || got["local_path"] != "/data/backups/backup.dump" {
		t.Errorf("got %#v", got)
	}
}

func TestRemoteDeleteEventSuccess(t *testing.T) {
	l, buf := newRecorder(t)
	l.RemoteDelete(context.Background(), "prod/postgres/backup.dump", "/incoming/backup.dump", nil)

	lines := decodeLines(t, buf)
	if lines[0]["level"] != "INFO" {
		t.Errorf("level = %v, want INFO", lines[0]["level"])
	}
}

func TestRemoteDeleteEventFailure(t *testing.T) {
	l, buf := newRecorder(t)
	l.RemoteDelete(context.Background(), "prod/postgres/backup.dump", "/incoming/backup.dump", errors.New("sftp: permission denied"))

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["level"] != "ERROR" {
		t.Errorf("level = %v, want ERROR", got["level"])
	}
	if got["error"] != "sftp: permission denied" {
		t.Errorf("error = %v", got["error"])
	}
}

func TestReconciliationEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Reconciliation(context.Background(), "prod/postgres/backup.dump", "remote_absent_local_final", "advance_to_complete")

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventReconciliation || got["scenario"] != "remote_absent_local_final" || got["action"] != "advance_to_complete" {
		t.Errorf("got %#v", got)
	}
}

func TestRetentionEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Retention(context.Background(), "prod/postgres/backup.dump", "prod/postgres", "daily", "keep")

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventRetention || got["tier"] != "daily" || got["decision"] != "keep" {
		t.Errorf("got %#v", got)
	}
}

func TestSnapshotRetentionApplyEventStatesItsOutcome(t *testing.T) {
	cases := []struct {
		outcome string
		level   string
		result  string
	}{
		{SnapshotRetentionApplied, "INFO", "success"},
		{SnapshotRetentionPartial, "WARN", "warn"},
		{SnapshotRetentionRefused, "WARN", "warn"},
	}
	for _, c := range cases {
		t.Run(c.outcome, func(t *testing.T) {
			l, buf := newRecorder(t)
			l.SnapshotRetentionApply(context.Background(), "prod/photos", "snapplan_1", "op_1", "alice", c.outcome, 3, 1, "a hold")

			lines := decodeLines(t, buf)
			if len(lines) != 1 {
				t.Fatalf("got %d lines, want 1", len(lines))
			}
			got := lines[0]
			if got["event"] != EventSnapshotRetentionApply || got["level"] != c.level || got["result"] != c.result || got["outcome"] != c.outcome {
				t.Errorf("got %#v, want level %s, result %s, outcome %s", got, c.level, c.result, c.outcome)
			}
			if got["backup_set"] != "prod/photos" || got["plan_id"] != "snapplan_1" || got["operation_id"] != "op_1" || got["actor"] != "alice" || got["deleted"] != float64(3) || got["refused"] != float64(1) || got["reason"] != "a hold" {
				t.Errorf("got %#v, want the set, plan, operation, actor, counts and reason", got)
			}
		})
	}
}

func TestRepositoryMaintenanceEventStatesItsOutcome_1700(t *testing.T) {
	cases := []struct {
		outcome string
		level   string
		result  string
	}{
		{RepositoryMaintenanceRan, "INFO", "success"},
		{RepositoryMaintenanceFailed, "ERROR", "error"},
		{RepositoryMaintenanceRefused, "WARN", "warn"},
	}
	for _, c := range cases {
		t.Run(c.outcome, func(t *testing.T) {
			l, buf := newRecorder(t)
			l.RepositoryMaintenance(context.Background(), "production-vault", "schedule", "full", c.outcome, "due", 4096, 1500*time.Millisecond)

			lines := decodeLines(t, buf)
			if len(lines) != 1 {
				t.Fatalf("got %d lines, want 1", len(lines))
			}
			got := lines[0]
			if got["event"] != EventRepositoryMaintenance || got["level"] != c.level || got["result"] != c.result || got["outcome"] != c.outcome {
				t.Errorf("got %#v, want level %s, result %s, outcome %s", got, c.level, c.result, c.outcome)
			}
			if got["repository_domain"] != "production-vault" || got["trigger"] != "schedule" || got["mode"] != "full" || got["reclaimed_bytes"] != float64(4096) || got["duration_ms"] != float64(1500) || got["reason"] != "due" {
				t.Errorf("got %#v, want the domain, trigger, mode, reclaimed bytes, duration and reason", got)
			}
		})
	}
}

func TestRetryEventAlwaysWarn(t *testing.T) {
	l, buf := newRecorder(t)
	l.Retry(context.Background(), "copy_to_local", 2, "transient", errors.New("connection reset"))

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["level"] != "WARN" {
		t.Errorf("level = %v, want WARN", got["level"])
	}
	if got["attempt"] != float64(2) || got["category"] != "transient" || got["error"] != "connection reset" {
		t.Errorf("got %#v", got)
	}
}

func TestStaleBackupEventAlwaysWarn(t *testing.T) {
	l, buf := newRecorder(t)
	l.StaleBackup(context.Background(), "prod/postgres", 40*time.Hour, 30*time.Hour)

	lines := decodeLines(t, buf)
	if lines[0]["level"] != "WARN" {
		t.Errorf("level = %v, want WARN", lines[0]["level"])
	}
}

func TestDiskPressureEventWarning(t *testing.T) {
	l, buf := newRecorder(t)
	l.DiskPressure(context.Background(), "/data", 1<<30, 100<<30, "warning")

	lines := decodeLines(t, buf)
	if lines[0]["level"] != "WARN" {
		t.Errorf("level = %v, want WARN", lines[0]["level"])
	}
	if lines[0]["threshold_level"] != "warning" {
		t.Errorf("threshold_level = %v, want %q", lines[0]["threshold_level"], "warning")
	}
}

func TestDiskPressureEventCritical(t *testing.T) {
	l, buf := newRecorder(t)
	l.DiskPressure(context.Background(), "/data", 1<<20, 100<<30, "critical")

	lines := decodeLines(t, buf)
	if lines[0]["level"] != "ERROR" {
		t.Errorf("level = %v, want ERROR", lines[0]["level"])
	}
	if lines[0]["threshold_level"] != "critical" {
		t.Errorf("threshold_level = %v, want %q", lines[0]["threshold_level"], "critical")
	}
}

// TestDiskPressureEventDoesNotShadowSeverityLevel is a regression test for
// a real bug caught while writing this package: DiskPressure's threshold
// field was originally also named "level", which collided with slog's own
// top-level severity field of the same name. encoding/json keeps the last
// of two duplicate JSON object keys rather than erroring, so the collision
// silently replaced the record's actual severity (INFO/WARN/ERROR) with
// whatever threshold string DiskPressure logged, in the decoded map. This
// asserts both fields survive, under their own names, at once.
func TestDiskPressureEventDoesNotShadowSeverityLevel(t *testing.T) {
	l, buf := newRecorder(t)
	l.DiskPressure(context.Background(), "/data", 1<<20, 100<<30, "critical")

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["level"] != "ERROR" {
		t.Errorf("severity level = %v, want ERROR (it may have been shadowed by threshold_level)", got["level"])
	}
	if got["threshold_level"] != "critical" {
		t.Errorf("threshold_level = %v, want %q", got["threshold_level"], "critical")
	}
}

func TestErrorEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Error(context.Background(), "load_config", errors.New("parsing config: yaml: line 3: mapping values are not allowed"))

	lines := decodeLines(t, buf)
	got := lines[0]
	if got["event"] != EventError || got["level"] != "ERROR" || got["op"] != "load_config" {
		t.Errorf("got %#v", got)
	}
}

// A deferred prune is a warning with the error that deferred it, never an
// error event: an alert rule counting errors must not count a lost race
// (#1247).
func TestActivityPruneDeferredEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.ActivityPruneDeferred(context.Background(), errors.New("context deadline exceeded"), time.Minute)

	lines := decodeLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	got := lines[0]
	if got["event"] != EventActivityPruneDeferred || got["level"] != "WARN" || got["error"] != "context deadline exceeded" || got["retry_in"] == nil {
		t.Errorf("got %#v", got)
	}
}

// A slow hold names what held the journal, for how long, and how many
// callers it kept waiting (#1247).
func TestJournalSlowHoldEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.JournalSlowHold(context.Background(), "DELETE FROM activity_events", 12*time.Second, 3)

	lines := decodeLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	got := lines[0]
	if got["event"] != EventJournalSlowHold || got["level"] != "WARN" || got["op"] != "DELETE FROM activity_events" ||
		got["held_ms"] != float64(12000) || got["waiters"] != float64(3) {
		t.Errorf("got %#v", got)
	}
}

// TestAlertEvent proves the proactive-alert line carries the typed kind,
// the backup set it was about, and the operator-facing text that went
// out, at LevelWarn.
func TestAlertEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.Alert(context.Background(), "STALE_BACKUP", "production/postgres-primary",
		"Backup set production/postgres-primary is STALE.")

	got := decodeLines(t, buf)[0]
	if got["event"] != EventAlert {
		t.Errorf("event = %v, want %q", got["event"], EventAlert)
	}
	if got["level"] != "WARN" {
		t.Errorf("level = %v, want WARN", got["level"])
	}
	if got["alert_kind"] != "STALE_BACKUP" || got["backup_set"] != "production/postgres-primary" {
		t.Errorf("alert line = %v, want the typed kind and backup set carried through", got)
	}
	if got["detail"] != "Backup set production/postgres-primary is STALE." {
		t.Errorf("detail = %v, want the delivered message", got["detail"])
	}
}

func TestScrubPassEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.ScrubPass(context.Background(), ScrubPassCounts{
		Trigger: "schedule", Scope: "all-due", Selected: 1000, Checked: 990, Passed: 980,
		Failed: 4, CouldNotComplete: 6, RequiresRestore: 0, SkippedHeld: 7, SkippedLeased: 3, BytesRead: 1 << 30,
	})
	line := decodeLines(t, buf)[0]
	if line["event"] != EventScrubPass {
		t.Fatalf("event = %v", line["event"])
	}
	// A pass with failures completed, and found something worth attention:
	// warn, not error. The scrub did its job.
	if line["result"] != string(ResultWarn) || line["level"] != "WARN" {
		t.Errorf("a pass with failures logged outcome=%v level=%v, want warn", line["result"], line["level"])
	}
	for k, want := range map[string]float64{"selected": 1000, "checked": 990, "passed": 980, "failed": 4,
		"could_not_complete": 6, "skipped_held": 7, "skipped_leased": 3} {
		if line[k] != want {
			t.Errorf("%s = %v, want %v", k, line[k], want)
		}
	}
}

func TestScrubPassEventWithoutFailuresIsSuccess(t *testing.T) {
	l, buf := newRecorder(t)
	l.ScrubPass(context.Background(), ScrubPassCounts{Trigger: "manual", Scope: "x", Selected: 2, Checked: 2, Passed: 2})
	line := decodeLines(t, buf)[0]
	if line["result"] != string(ResultSuccess) {
		t.Errorf("outcome = %v, want success", line["result"])
	}
}

// #1200: a pass an operator started carries its operation id, and says when
// it was cancelled; a scheduled one carries neither.
func TestScrubLinesCarryTheOperationIDOfAScrubNow(t *testing.T) {
	l, buf := newRecorder(t)
	l.ScrubPass(context.Background(), ScrubPassCounts{Trigger: "manual", Scope: "set a/b", OpID: "op-1", Cancelled: true, Selected: 1})
	l.ScrubFailure(context.Background(), ScrubFailureInfo{OpID: "op-1", Artifact: "a/b/c.dump", Medium: "local", Class: "content", Reason: "bad"})
	l.ScrubPass(context.Background(), ScrubPassCounts{Trigger: "schedule", Scope: "all due"})
	l.ScrubFailure(context.Background(), ScrubFailureInfo{Artifact: "a/b/c.dump", Medium: "local", Class: "content", Reason: "bad"})
	lines := decodeLines(t, buf)
	if lines[0]["op_id"] != "op-1" || lines[0]["cancelled"] != true || lines[1]["op_id"] != "op-1" {
		t.Errorf("a scrub now's lines = %v / %v, want op_id on both and cancelled on the pass", lines[0], lines[1])
	}
	for _, l := range lines[2:] {
		if _, ok := l["op_id"]; ok {
			t.Errorf("a scheduled line carries op_id: %v", l)
		}
		if _, ok := l["cancelled"]; ok {
			t.Errorf("a scheduled line carries cancelled: %v", l)
		}
	}
}

// #1200: a scrub now writes a start line that carries its operation id, so a
// run that is still going (or selected nothing) is on the record by that id.
func TestAScrubNowWritesAStartLineWithItsOperationID(t *testing.T) {
	l, buf := newRecorder(t)
	l.ScrubStart(context.Background(), ScrubStartInfo{Trigger: "manual", Scope: "set a/b", OpID: "op-1"})
	line := decodeLines(t, buf)[0]
	if line["event"] != EventScrubStart || line["op_id"] != "op-1" || line["trigger"] != "manual" || line["scope"] != "set a/b" {
		t.Fatalf("line = %#v", line)
	}
}

// #1200: a recovery test stopped on request says so in a field of its own,
// rather than in the wording of its reason.
func TestARecoveryTestStoppedOnRequestSaysCancelledAsAField(t *testing.T) {
	l, buf := newRecorder(t)
	l.RecoveryTestEnd(context.Background(), "op-1", "a/b", "a/b/c.dump", "v", time.Second, ResultWarn, "stopped", true)
	l.RecoveryTestEnd(context.Background(), "op-2", "a/b", "a/b/c.dump", "v", time.Second, ResultWarn, "shutdown", false)
	lines := decodeLines(t, buf)
	if lines[0]["cancelled"] != true {
		t.Errorf("a cancelled end line = %v, want cancelled=true", lines[0])
	}
	if _, ok := lines[1]["cancelled"]; ok {
		t.Errorf("an end line that was not cancelled carries cancelled: %v", lines[1])
	}
}

func TestScrubFailureEventCarriesNoRawControlBytes(t *testing.T) {
	l, buf := newRecorder(t)
	l.ScrubFailure(context.Background(), ScrubFailureInfo{Artifact: "prod/pg/a.dump", Medium: "local", Class: "content", Reason: "bad\x1b[31m\x00 bytes"})
	line := decodeLines(t, buf)[0]
	if line["event"] != EventScrubFailure || line["result"] != string(ResultWarn) {
		t.Fatalf("line = %#v", line)
	}
	reason, _ := line["reason"].(string)
	for _, r := range reason {
		if r < 0x20 || r == 0x7f {
			t.Errorf("reason carries control byte %#x: %q", r, reason)
		}
	}
	if line["artifact"] != "prod/pg/a.dump" || line["medium"] != "local" || line["class"] != "content" {
		t.Errorf("line = %#v", line)
	}
}

func TestRecoveryTestEventStatesTheGateAndTheTermination(t *testing.T) {
	l, buf := newRecorder(t)
	l.RecoveryTest(context.Background(), RecoveryTestFacts{
		Artifact: "prod/pg/a.dump", Medium: "local", PlacementID: 42, State: "passed", DigestMatched: "matched",
		ValidatorID: "pg-restore-check", Termination: "exited", Cleanup: "removed",
	})
	line := decodeLines(t, buf)[0]
	if line["event"] != EventRecoveryTest || line["result"] != string(ResultSuccess) {
		t.Fatalf("line = %#v", line)
	}
	if line["placement_id"] != float64(42) {
		t.Errorf("placement_id = %v", line["placement_id"])
	}
	for k, want := range map[string]string{"digest": "matched", "validator": "pg-restore-check", "termination": "exited", "state": "passed"} {
		if line[k] != want {
			t.Errorf("%s = %v, want %q", k, line[k], want)
		}
	}
}

func TestRecoveryTestEventIsNeverAQuietSuccessWhenCleanupFailedOrNothingWasTested(t *testing.T) {
	for name, tc := range map[string]struct {
		facts RecoveryTestFacts
		want  Result
	}{
		"pass with a cleanup failure": {RecoveryTestFacts{State: "passed", Cleanup: "failed"}, ResultWarn},
		"failure":                     {RecoveryTestFacts{State: "failed"}, ResultWarn},
		"refused for cost":            {RecoveryTestFacts{State: "refused_for_cost"}, ResultWarn},
		"could not complete":          {RecoveryTestFacts{State: "could_not_complete"}, ResultWarn},
		"not configured":              {RecoveryTestFacts{State: "not_configured"}, ResultInfo},
	} {
		t.Run(name, func(t *testing.T) {
			l, buf := newRecorder(t)
			l.RecoveryTest(context.Background(), tc.facts)
			if got := decodeLines(t, buf)[0]["result"]; got != string(tc.want) {
				t.Errorf("result = %v, want %v", got, tc.want)
			}
		})
	}
}

// The four key-custody events each carry a result, the key id, and (for an
// export) the digest, and a failed one is logged at the failure level.
func TestKeyCustodyEventsCarryAResultAndNoMaterial(t *testing.T) {
	for _, result := range []Result{ResultSuccess, ResultError} {
		l, buf := newRecorder(t)
		ctx := context.Background()
		l.KeyCreated(ctx, "k1", result)
		l.KeyRotated(ctx, "k1", "k2", result)
		l.KeyBundleExported(ctx, "k2", "abc123", result)
		l.KeyBundleConfirmed(ctx, "k2", result)

		lines := decodeLines(t, buf)
		events := []string{EventKeyCreated, EventKeyRotated, EventKeyBundleExported, EventKeyBundleConfirmed}
		if len(lines) != len(events) {
			t.Fatalf("%d lines, want %d", len(lines), len(events))
		}
		for i, line := range lines {
			if line["event"] != events[i] || line["result"] != string(result) || line["level"] != result.Level().String() {
				t.Errorf("%s with %s: got %#v", events[i], result, line)
			}
		}
		if lines[2]["digest"] != "abc123" || lines[2]["key_id"] != "k2" || lines[1]["previous_key_id"] != "k1" {
			t.Errorf("export/rotate attributes missing: %#v %#v", lines[2], lines[1])
		}
	}
}

// The four encrypted-copy stage events and the key retirement are #992's FR-23
// catalog additions: each carries a result, names the copy by artifact and
// medium, and a failed one is logged at the failure level. None of them has
// anywhere to put material (the typed methods take ids and names), and the
// key id is the only key-related string they carry.
func TestEncryptedCopyStageEventsCarryAResultAndNoMaterial_992(t *testing.T) {
	for _, result := range []Result{ResultSuccess, ResultError} {
		l, buf := newRecorder(t)
		ctx := context.Background()
		l.CopyEncrypting(ctx, "prod/pg/a.dump", "offsite", result)
		l.CopyUploadingEncrypted(ctx, "prod/pg/a.dump", "offsite", result)
		l.CopyVerifyingStored(ctx, "prod/pg/a.dump", "offsite", result)
		l.CopyDecryptVerifying(ctx, "prod/pg/a.dump", "offsite", "k0123", result)
		l.KeyRetired(ctx, "k0123", result)

		lines := decodeLines(t, buf)
		events := []string{EventCopyEncrypting, EventCopyUploadingEncrypted, EventCopyVerifyingStored, EventCopyDecryptVerifying, EventKeyRetired}
		if len(lines) != len(events) {
			t.Fatalf("%d lines, want %d", len(lines), len(events))
		}
		for i, line := range lines {
			if line["event"] != events[i] || line["result"] != string(result) || line["level"] != result.Level().String() {
				t.Errorf("%s with %s: got %#v", events[i], result, line)
			}
		}
		for i := 0; i < 4; i++ {
			if lines[i]["artifact"] != "prod/pg/a.dump" || lines[i]["medium"] != "offsite" {
				t.Errorf("%s does not name its copy: %#v", events[i], lines[i])
			}
		}
		if lines[3]["key_id"] != "k0123" || lines[4]["key_id"] != "k0123" {
			t.Errorf("the decrypt-verify and the retirement must name the key id: %#v %#v", lines[3], lines[4])
		}
	}
}

// A nil Logger is a safe no-op for the new methods too, which is what lets
// the move engine carry an optional logger.
func TestEncryptedCopyStageEventsAreNilSafe_992(t *testing.T) {
	var l *Logger
	ctx := context.Background()
	l.CopyEncrypting(ctx, "a", "m", ResultSuccess)
	l.CopyUploadingEncrypted(ctx, "a", "m", ResultSuccess)
	l.CopyVerifyingStored(ctx, "a", "m", ResultSuccess)
	l.CopyDecryptVerifying(ctx, "a", "m", "k", ResultSuccess)
	l.KeyRetired(ctx, "k", ResultSuccess)
}

// EPIC O, #901: an alert destination that cannot be read is the manager
// failing at its job, so it is an error with an error result; the heal is a
// success. Neither line carries anything but the state and the reason.
func TestAlertDestinationEvent(t *testing.T) {
	l, buf := newRecorder(t)
	l.AlertDestination(context.Background(), "unresolvable", "the secret file does not exist")
	l.AlertDestination(context.Background(), "ok", "")
	lines := decodeLines(t, buf)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
	bad, good := lines[0], lines[1]
	if bad["event"] != EventAlertDestination || bad["level"] != "ERROR" || bad["result"] != "error" || bad["status"] != "unresolvable" || bad["detail"] != "the secret file does not exist" {
		t.Errorf("unreadable line = %v", bad)
	}
	if good["event"] != EventAlertDestination || good["level"] != "INFO" || good["result"] != "success" || good["status"] != "ok" {
		t.Errorf("healed line = %v", good)
	}
	if _, has := good["detail"]; has {
		t.Errorf("the healed line carries a detail it has no use for: %v", good)
	}
}
