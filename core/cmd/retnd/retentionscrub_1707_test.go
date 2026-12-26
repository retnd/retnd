package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func seedHashed1707(t *testing.T, f retentionApplyFixture, name string, daysAgo int, content string) {
	t.Helper()
	ctx := context.Background()
	j, err := state.Open(ctx, filepath.Join(filepath.Dir(f.configPath), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j.Close() }()
	artifact, err := model.NewArtifactID(f.set, name)
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(f.localDir, name)
	if err := os.WriteFile(local, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	digest := hex.EncodeToString(sum[:])
	size := int64(len(content))
	at := time.Now().UTC().Add(-time.Duration(daysAgo) * 24 * time.Hour)
	if _, err := j.Discover(ctx, artifact, name+"-discover", "/backups/"+name, state.RemoteIdentity{}, at); err != nil {
		t.Fatal(err)
	}
	if _, err := j.RecordTransition(ctx, state.Transition{
		Artifact: artifact, Key: name + "-complete",
		From: string(lifecycle.Discovered), To: string(lifecycle.Complete),
		OccurredAt: at, LocalPath: &local,
		Transfer: &state.TransferResult{BytesTransferred: size, Checksummed: true},
		Hashes:   &state.HashUpdate{Hash: digest, Alg: "sha256"},
		Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: local, Size: &size, Hash: digest, HashAlg: "sha256",
			VerificationClass: state.VerificationContent, Status: state.PlacementActive},
	}); err != nil {
		t.Fatal(err)
	}
}

func stateOf1707(t *testing.T, f retentionApplyFixture, name string) string {
	t.Helper()
	j, err := state.Open(context.Background(), filepath.Join(filepath.Dir(f.configPath), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j.Close() }()
	id, err := model.NewArtifactID(f.set, name)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := j.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return rec.State
}

func TestAScrubAfterRetentionDeletedAFileOnPurposeDoesNotCallItLost_1707(t *testing.T) {
	f := writeRetentionApplyConfig(t)
	seedHashed1707(t, f, "today.dump", 0, "inside the daily window")
	seedHashed1707(t, f, "forty-days-old.dump", 40, "outside every window")
	seedHashed1707(t, f, "four-hundred-days-old.dump", 400, "outside every window as well")

	var code int
	out := captureStdout(t, func() {
		code = run([]string{"retention", "--config", f.configPath, "apply", f.set.String(), "--acknowledge"})
	})
	if code != 0 {
		t.Fatalf("retention apply: %d\n%s", code, out)
	}
	before := map[string]string{}
	for _, n := range []string{"today.dump", "forty-days-old.dump", "four-hundred-days-old.dump"} {
		before[n] = stateOf1707(t, f, n)
	}
	t.Logf("after apply: %v", before)

	captureStderr(t, func() {
		scrubOut := captureStdout(t, func() {
			code = run([]string{"scrub", "--config", f.configPath, f.set.String()})
		})
		t.Logf("scrub exit %d:\n%s", code, scrubOut)
	})
	for n, was := range before {
		if got := stateOf1707(t, f, n); got != was {
			t.Errorf("%s was %s after the apply and is %s after a scrub", n, was, got)
		}
		if got := stateOf1707(t, f, n); got == "QUARANTINED_LOST" {
			t.Errorf("%s reads QUARANTINED_LOST: retention deleted it on purpose", n)
		}
	}
}

func TestAScrubAfterAFileWasRemovedByHandCallsItLost_1707(t *testing.T) {
	f := writeRetentionApplyConfig(t)
	seedHashed1707(t, f, "today.dump", 0, "inside the daily window")
	if err := os.Remove(filepath.Join(f.localDir, "today.dump")); err != nil {
		t.Fatal(err)
	}
	captureStderr(t, func() {
		captureStdout(t, func() { run([]string{"scrub", "--config", f.configPath, f.set.String()}) })
	})
	if got := stateOf1707(t, f, "today.dump"); got != "QUARANTINED_LOST" {
		t.Fatalf("a file that vanished by hand reads %s, want QUARANTINED_LOST", got)
	}
}
