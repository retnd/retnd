package placement_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/secretref"
	"github.com/retnd/retnd/core/internal/state"
)

const stderrCanary1513 = "RETND-STDERR-CANARY-1513"

type commandKey1513 struct {
	ref     secretref.Ref
	counter string
}

func (c commandKey1513) runs(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(c.counter)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(b, []byte("\n"))
}

func newCommandKey1513(t *testing.T, mode string) commandKey1513 {
	t.Helper()
	stub, err := filepath.Abs(filepath.Join("..", "keycustody", "testdata", "resolver.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	material, _, err := keycustody.AgeFormat{}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "identity.txt")
	if err := os.WriteFile(key, append(append([]byte(nil), material...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(dir, "runs")
	return commandKey1513{ref: secretref.Ref{Command: []string{stub, mode, counter, key}}, counter: counter}
}

func provisionCommand1513(t *testing.T, f *fixture, ref secretref.Ref) *keycustody.Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "keys")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keys, err := keycustody.Open(dir, keycustody.NewJournalRegistry(f.journal), keycustody.AgeFormat{})
	if err != nil {
		t.Fatalf("keycustody.Open: %v", err)
	}
	keys.UseExternalRefs(func() []secretref.Ref { return []secretref.Ref{ref} })
	f.engine.Sets = fixedSets{set: config.BackupSet{
		Name: testSet, ID: f.artifact.Set, LocalPath: f.localDir,
		RetainedCopyEncryption: config.RetainedCopyEncryption{
			Mode:        config.RetainedCopyEncryptionRequired,
			KeyProvider: config.RetainedCopyKeyProvider{External: &config.SecretSource{Command: ref.Command}},
		},
	}}
	f.engine.Keys = keys
	f.engine.MaxMovesPerCycle = 10
	return keys
}

func fiveCopies1513(t *testing.T, f *fixture) []placement.Plan {
	t.Helper()
	plans := []placement.Plan{{Artifact: f.artifact, DestinationMedium: testMedium}}
	for i := 1; i < 5; i++ {
		a := model.ArtifactID{Set: f.artifact.Set, Name: fmt.Sprintf("2026-09-0%dT00-00-00Z.dump", i+1)}
		content := append([]byte(fmt.Sprintf("copy %d of five: ", i)), f.content...)
		p := filepath.Join(f.localDir, a.Name)
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatal(err)
		}
		seedArtifact(t, f.journal, a, p, content, "COMPLETE", true)
		plans = append(plans, placement.Plan{Artifact: a, DestinationMedium: testMedium})
	}
	return plans
}

func allMoveErrors1513(t *testing.T, f *fixture, plans []placement.Plan) []string {
	t.Helper()
	var out []string
	for _, p := range plans {
		moves, err := f.journal.MovesForArtifact(f.ctx, p.Artifact)
		if err != nil {
			t.Fatal(err)
		}
		for _, mv := range moves {
			out = append(out, mv.Error)
		}
	}
	return out
}

func TestAFailedResolutionIsNotRetriedPerCopy_1513(t *testing.T) {
	f := newFixture(t, fixtureOpts{content: multiChunk()})
	key := newCommandKey1513(t, "fail")
	provisionCommand1513(t, f, key.ref)
	plans := fiveCopies1513(t, f)

	report, err := f.engine.RunCycle(f.ctx, plans)
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	f.guard.fail()
	if report.Completed != 0 {
		t.Fatalf("%d copies completed under a key whose command exits 1", report.Completed)
	}
	if n := f.medium.uploadCount(); n != 0 {
		t.Fatalf("%d upload(s) under a key that never resolved", n)
	}
	if got := key.runs(t); got != 1 {
		t.Fatalf("the failing command ran %d times for five copies in one cycle, want 1", got)
	}
	for _, msg := range allMoveErrors1513(t, f, plans) {
		if strings.Contains(msg, stderrCanary1513) {
			t.Fatalf("the engine's refusal carries the command's stderr: %q", msg)
		}
	}
}

func TestASecondFailureIsNeverReachedInsideOneRun_1513(t *testing.T) {
	f := newFixture(t, fixtureOpts{content: multiChunk()})
	key := newCommandKey1513(t, "once")
	provisionCommand1513(t, f, key.ref)
	plans := fiveCopies1513(t, f)

	report, err := f.engine.RunCycle(f.ctx, plans)
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	f.guard.fail()
	if got := key.runs(t); got != 1 {
		t.Fatalf("a command that fails on its second call ran %d times in one cycle, want 1 (move errors: %q)", got, allMoveErrors1513(t, f, plans))
	}
	if report.Completed != len(plans) {
		t.Fatalf("%d of %d copies completed: a second resolution was reached inside one cycle (move errors: %q)", report.Completed, len(plans), allMoveErrors1513(t, f, plans))
	}
}

func TestTheCommandKeySourceWorkedExample_1513(t *testing.T) {
	t.Run("a valid key resolves and the copy is written and decrypt-verified", func(t *testing.T) {
		f := newFixture(t, fixtureOpts{content: multiChunk()})
		key := newCommandKey1513(t, "ok")
		keys := provisionCommand1513(t, f, key.ref)

		report := f.runCycle()
		f.guard.fail()
		if report.Completed != 1 {
			t.Fatalf("the move did not complete: %+v (move error %q)", report, f.onlyMove().Error)
		}
		if !bytes.HasPrefix(f.medium.bytesAt(f.key), []byte("age-encryption.org/v1\n")) {
			t.Fatal("the object on the medium is not an age stream")
		}
		p, ok := f.placement(testMedium)
		if !ok || p.VerificationClass != state.VerificationContent {
			t.Fatalf("placement %+v ok %v, want a content-class copy", p, ok)
		}
		enc, ok, err := f.journal.PlacementEncryption(f.ctx, f.artifact, testMedium)
		if err != nil || !ok {
			t.Fatalf("PlacementEncryption = %+v, %v, %v", enc, ok, err)
		}
		all, err := keys.Keys(f.ctx)
		if err != nil || len(all) != 1 || all[0].ID != enc.KeyID || all[0].Provider != keycustody.ProviderExternal {
			t.Fatalf("registry %+v (err %v), want one external row named by the copy's record %s", all, err, enc.KeyID)
		}
	})
	t.Run("a command that exits 1 is refused before anything is staged", func(t *testing.T) {
		f := newFixture(t, fixtureOpts{content: multiChunk()})
		key := newCommandKey1513(t, "fail")
		provisionCommand1513(t, f, key.ref)

		f.runCycle()
		f.guard.fail()
		mv := f.onlyMove()
		if placement.Phase(mv.Phase) == placement.Done {
			t.Fatal("a copy completed under a command that exits 1")
		}
		if n := f.medium.uploadCount(); n != 0 {
			t.Fatalf("%d upload(s) before the key was known to resolve", n)
		}
		if _, ok := f.placement(testMedium); ok {
			t.Fatal("a destination placement was recorded")
		}
		if entries, _ := os.ReadDir(filepath.Join(f.localDir, placement.StagingDirName)); len(entries) != 0 {
			t.Fatalf("staging holds %d entries after a refusal", len(entries))
		}
		if !strings.Contains(mv.Error, placement.ErrKeyUnresolvable.Error()) {
			t.Fatalf("the refusal %q is not the key-unresolvable class", mv.Error)
		}
		if !f.localExists() {
			t.Fatal("the local source is gone")
		}
	})
}

func TestACycleRecordsWhatItResolvedAsTheKeysLastCheck_1513(t *testing.T) {
	f := newFixture(t, fixtureOpts{content: multiChunk()})
	key := newCommandKey1513(t, "ok")
	keys := provisionCommand1513(t, f, key.ref)

	report := f.runCycle()
	f.guard.fail()
	if report.Completed != 1 {
		t.Fatalf("the move did not complete: %+v (move error %q)", report, f.onlyMove().Error)
	}
	if got := key.runs(t); got != 1 {
		t.Fatalf("one cycle ran the command %d times, want 1", got)
	}
	all, err := keys.Keys(f.ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("registry %+v (err %v), want one external row", all, err)
	}
	reason, at, checked := keys.LastExternalCheck(all[0].ID)
	if !checked || reason != "" {
		t.Fatalf("after a cycle the key's last check is %q (checked %v), want checked and resolved", reason, checked)
	}
	if age := time.Since(at); age < -time.Minute || age > time.Minute {
		t.Errorf("the check is stamped %v from now, want the moment the cycle resolved the key", age)
	}
	if got := key.runs(t); got != 1 {
		t.Errorf("reading the last check ran the command again (%d runs)", got)
	}
}
