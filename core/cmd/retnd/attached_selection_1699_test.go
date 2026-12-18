package main

import (
	"testing"
)

// The attached half of #1699's CLI writes: with an engine running, "settings
// patch" and "backup-set retention" go over the API rather than to the file,
// so selection has to survive the route as well as the CLI. The fake engine
// stands in for apps/common/webhost here, and these read what the service
// behind it holds after the write.

func TestAttachedSettingsPatchPolicyFileKeepsSelection_1699(t *testing.T) {
	cliConfig := writeTestConfig(t)
	engine := startFakeEngineFor(t, cliConfig)
	engine.attach(t)
	var code int
	stderr := captureStderr(t, func() {
		code = captureStdoutCode(t, func() int {
			return run([]string{"settings", "--config", cliConfig, "patch", "--policy-file", writePolicy(t, additionalPolicy)})
		})
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got, err := engine.svc.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Retention.Selection != "additional" {
		t.Errorf("attached settings patch --policy-file left selection %q, want additional", got.Retention.Selection)
	}
}

func TestAttachedSettingsPatchSelectionFlagKeepsSelection_1699(t *testing.T) {
	cliConfig := writeTestConfig(t)
	engine := startFakeEngineFor(t, cliConfig)
	engine.attach(t)
	var code int
	stderr := captureStderr(t, func() {
		code = captureStdoutCode(t, func() int {
			return run([]string{"settings", "--config", cliConfig, "patch", "--policy-file", writePolicy(t, overlappingTiersPolicy), "--selection", "additional"})
		})
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got, err := engine.svc.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Retention.Selection != "additional" {
		t.Errorf("attached settings patch --selection left selection %q, want additional", got.Retention.Selection)
	}
}

func TestAttachedBackupSetRetentionKeepsSelection_1699(t *testing.T) {
	cliConfig := writeTestConfigWithDeploymentPolicy(t)
	engine := startFakeEngineFor(t, cliConfig)
	engine.attach(t)
	var code int
	stderr := captureStderr(t, func() {
		code = captureStdoutCode(t, func() int {
			return run(retentionArgs(cliConfig, "--policy-file", writePolicy(t, additionalPolicy)))
		})
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got, err := engine.svc.BackupSetRetention(t.Context(), cliSet)
	if err != nil {
		t.Fatal(err)
	}
	if got.Override == nil || got.Override.Selection != "additional" {
		t.Errorf("attached backup-set retention --policy-file dropped the selection: override %+v", got.Override)
	}
	if got.Effective.Selection != "additional" {
		t.Errorf("attached backup-set retention: effective selection %q, want additional", got.Effective.Selection)
	}
}
