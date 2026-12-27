package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestTheServingStartSettlesAnOperationAStoppedProcessLeft_1883(t *testing.T) {
	ctx := context.Background()
	configPath := configWithALocalHookAndNoRunner(t)
	first, closeFirst, err := service.Open(ctx, configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := openWorkflowEngineOn(ctx, first, nil); err != nil {
		t.Fatal(err)
	}
	op, err := first.SubmitRunCycle(ctx, service.RunCycleRequest{IdempotencyKey: "1883", Actor: "tester", ConfigRevision: first.ConfigRevision()})
	if err != nil {
		t.Fatal(err)
	}
	awaitOperation(t, first, op.ID)
	if err := closeFirst(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(configPath), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE operations SET status = 'running', finished_at = NULL, error = '' WHERE operation_id = ?", op.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	second, closeSecond, err := service.Open(ctx, configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeSecond() })
	if err := openWorkflowEngineOn(ctx, second, nil); err != nil {
		t.Fatal(err)
	}
	got, err := second.GetOperation(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" || got.Error != "interrupted by restart" {
		t.Errorf("a serving start left the operation of the process before it %s (%q), want failed and interrupted by restart", got.Status, got.Error)
	}
}
