package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/service"
)

var inFlight_1883 = []state.OperationRequest{
	{OperationID: "op-1883-cycle", Action: service.ActionRunCycle},
	{OperationID: "op-1883-queued", Action: service.ActionRunCycle},
	{OperationID: "op-1883-apply", Action: service.ActionRetentionApply},
	{OperationID: "op-1883-snapshots", Action: service.ActionSnapshotRetentionApply},
}

func openJournal_1883(t *testing.T, configPath string) *state.Journal {
	t.Helper()
	j, err := state.Open(context.Background(), journalNamedByTestConfig(t, configPath))
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func leaveWorkInFlight_1883(t *testing.T, configPath string) {
	t.Helper()
	ctx := context.Background()
	j := openJournal_1883(t, configPath)
	for _, op := range inFlight_1883 {
		op.IdempotencyKey, op.Actor, op.BackupSet = op.OperationID, "engine", set1609
		op.ConfigRevision, op.Parameters, op.CreatedAt = "rev-1883", "{}", time.Now()
		if _, err := j.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		if op.OperationID == "op-1883-queued" {
			continue
		}
		if err := j.MarkOperationRunning(ctx, op.OperationID, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	artifact := model.ArtifactID{Set: model.BackupSetID{Source: "production", Set: "postgres-primary"}, Name: "backup.dump"}
	if _, err := j.RecordRetentionIntent(state.WithOperation(ctx, "op-1883-apply"), artifact, state.MediumLocal, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
}

func workInFlight_1883(t *testing.T, configPath string) string {
	t.Helper()
	ctx := context.Background()
	j := openJournal_1883(t, configPath)
	defer func() { _ = j.Close() }()
	var out strings.Builder
	for _, op := range inFlight_1883 {
		got, err := j.GetOperation(ctx, op.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&out, "%s %s %q\n", got.OperationID, got.Status, got.Error)
	}
	open, err := j.OpenRetentionIntents(ctx, "op-1883-apply")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&out, "%d open delete(s)\n", len(open))
	return out.String()
}

func TestAReadLeavesTheRunningEnginesWorkAlone_1883(t *testing.T) {
	for _, args := range [][]string{
		{"activity"},
		{"assurance", "show", "op-1883-nothing-on-record"},
		{"drives"},
		{"sources", "--json"},
		{"artifacts", "--json"},
		{"backup-set", "show", set1609},
		{"backup-set", "retention", set1609},
		{"retention", set1609, "--json"},
		{"settings"},
		{"storage"},
		{"storage-costs"},
		{"medium", "list"},
		{"quarantine", "list"},
		{"snapshot", "list", set1609},
		{"workflow", "run", "list"},
		{"assurance", "list"},
		{"assurance", "validators", "list"},
		{"encryption", "policy"},
		{"encryption", "key", "list"},
		{"repository", "health"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			configPath := seededDeployment(t)
			leaveWorkInFlight_1883(t, configPath)
			release, err := service.AnnounceServing(configPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = release() })
			t.Setenv(apiURLEnv, "")
			before := workInFlight_1883(t, configPath)

			code, out := runReadCapturingBothStreams(t, append(args, "--config", configPath))

			t.Logf("exit %d", code)
			if after := workInFlight_1883(t, configPath); after != before {
				t.Errorf("a read changed what the running engine is doing\nbefore:\n%s\nafter:\n%s\nit printed:\n%s", before, after, out)
			}
		})
	}
}

func TestAStartSettlesWhatAStoppedProcessLeft_1883(t *testing.T) {
	configPath := seededDeployment(t)
	leaveWorkInFlight_1883(t, configPath)

	_, _, cleanup, err := openServingDataPlane(context.Background(), configPath)
	if err != nil {
		t.Fatal(err)
	}
	cleanup()

	after := workInFlight_1883(t, configPath)
	if strings.Count(after, " failed \"interrupted by restart") != len(inFlight_1883) || !strings.Contains(after, "0 open delete(s)") {
		t.Errorf("a start left work of the process before it unsettled:\n%s", after)
	}
}
