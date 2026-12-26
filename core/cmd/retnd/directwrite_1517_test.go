package main

import (
	"context"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func keptOnePolicy1517(t *testing.T) (configPath, first string) {
	t.Helper()
	clearTheRoute(t)
	configPath = writeTestConfig(t)
	first = keyFile1517(t, "first.key")
	second := keyFile1517(t, "second.key")
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--mode", "required", "--external-file", first, "--config", configPath); code != exitOK {
		t.Fatalf("pointing at %s exited %d: %s", first, code, out)
	}
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--external-file", second, "--keep-previous", "--config", configPath); code != exitOK {
		t.Fatalf("pointing at %s exited %d: %s", second, code, out)
	}
	return configPath, first
}

func TestADirectForgetAndResetEachLeaveAnAuditLine_1517(t *testing.T) {
	configPath, first := keptOnePolicy1517(t)
	code, out := runCapturing(t, "encryption", "policy", "patch", "--forget-previous", "file "+first, "--config", configPath)
	if code != exitOK || !strings.Contains(out, "api_action") || !strings.Contains(out, "--forget-previous") || !strings.Contains(out, "\"actor\":\"cli\"") {
		t.Fatalf("a direct forget exited %d and left no audit line naming the command and the actor:\n%s", code, out)
	}
	code, out = runCapturing(t, "encryption", "policy", "reset", "--config", configPath)
	if code != exitOK || !strings.Contains(out, "api_action") || !strings.Contains(out, "encryption policy reset") || !strings.Contains(out, "\"actor\":\"cli\"") {
		t.Fatalf("a direct reset exited %d and left no audit line naming the command and the actor:\n%s", code, out)
	}
}

func TestADirectForgetAndResetAreRefusedWhileAnotherProcessWritesCopies_1517(t *testing.T) {
	configPath, first := keptOnePolicy1517(t)
	release, err := service.HoldCopyWriting(configPath)
	if err != nil {
		t.Fatal(err)
	}
	code, out := runCapturing(t, "encryption", "policy", "patch", "--forget-previous", "file "+first, "--config", configPath)
	if code == exitOK {
		t.Fatalf("a direct forget went through while another process writes copies:\n%s", out)
	}
	if code, out = runCapturing(t, "encryption", "policy", "reset", "--config", configPath); code == exitOK {
		t.Fatalf("a direct reset went through while another process writes copies:\n%s", out)
	}
	_, view := runCapturing(t, "encryption", "policy", "--config", configPath)
	if !strings.Contains(view, first) {
		t.Fatalf("a refused forget or reset changed the policy:\n%s", view)
	}
	release()
	if code, out = runCapturing(t, "encryption", "policy", "reset", "--config", configPath); code != exitOK {
		t.Fatalf("a direct reset after the other process finished exited %d: %s", code, out)
	}
}

func TestARunHoldsTheCopyWritingLockUntilItEnds_1517(t *testing.T) {
	configPath, _ := keptOnePolicy1517(t)
	_, _, cleanup, err := openBackupDataPlane(context.Background(), configPath)
	if err != nil {
		t.Fatal(err)
	}
	if code, out := runCapturing(t, "encryption", "policy", "reset", "--config", configPath); code == exitOK {
		t.Fatalf("a direct reset went through while a run holds the data plane:\n%s", out)
	}
	cleanup()
	if code, out := runCapturing(t, "encryption", "policy", "reset", "--config", configPath); code != exitOK {
		t.Fatalf("a direct reset after the run ended exited %d: %s", code, out)
	}
}
