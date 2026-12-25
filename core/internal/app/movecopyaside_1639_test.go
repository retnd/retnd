package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/recovery"
	"github.com/retnd/retnd/core/internal/transport"
)

const sidecar1639 = "{\"format_version\":1,\"artifact\":\"the sidecar the commit wrote\"}"

func withSidecar1639(t *testing.T, fx deadEndFixture) string {
	t.Helper()
	path := recovery.ManifestPath(fx.localDir, fx.artifact.Name)
	mustWriteFile(t, path, sidecar1639)
	return path
}

func asideDir1639(fx deadEndFixture) string {
	return filepath.Join(fx.localDir, ".aside")
}

func asideEntries1639(t *testing.T, fx deadEndFixture) []string {
	t.Helper()
	entries, err := os.ReadDir(asideDir1639(fx))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading %s: %v", asideDir1639(fx), err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

var stamp1639 = regexp.MustCompile(`^\d{8}T\d{6}Z$`)

func splitAside1639(t *testing.T, fx deadEndFixture) (copyName, sidecarName string) {
	t.Helper()
	names := asideEntries1639(t, fx)
	if len(names) != 2 {
		t.Fatalf(".aside holds %v, want the copy and its sidecar", names)
	}
	for _, n := range names {
		switch {
		case strings.HasPrefix(n, fx.artifact.Name+".manifest.json."):
			sidecarName = n
		case strings.HasPrefix(n, fx.artifact.Name+"."):
			copyName = n
		}
	}
	if copyName == "" || sidecarName == "" {
		t.Fatalf(".aside holds %v, want %s.<stamp> and %s.manifest.json.<stamp>", names, fx.artifact.Name, fx.artifact.Name)
	}
	copyStamp := strings.TrimPrefix(copyName, fx.artifact.Name+".")
	sidecarStamp := strings.TrimPrefix(sidecarName, fx.artifact.Name+".manifest.json.")
	if !stamp1639.MatchString(copyStamp) || copyStamp != sidecarStamp {
		t.Errorf("the suffixes are %q and %q, want one UTC timestamp on both", copyStamp, sidecarStamp)
	}
	return copyName, sidecarName
}

func moveAside1639() RetryOptions { return RetryOptions{MoveCopyAside: true} }

func TestRetryMovesAMismatchedCopyAsideWhenTheOperatorSaysSo_1639(t *testing.T) {
	for _, kind := range []string{"remote-rewritten", "copy-damaged"} {
		t.Run(kind, func(t *testing.T) {
			fx := ownCopyMismatch1611(t, kind)
			sidecar := withSidecar1639(t, fx)
			ctx := context.Background()
			old := fileHash1594(t, fx.final)

			if err := fx.svc.RetryFailedIngestion(ctx, fx.artifact, "moving it aside", moveAside1639()); err != nil {
				t.Fatalf("retry with the acknowledgement: %v", err)
			}
			if _, err := os.Stat(fx.final); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the copy is still at %s after the move (%v)", fx.final, err)
			}
			if _, err := os.Stat(sidecar); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the sidecar was left behind at %s (%v)", sidecar, err)
			}
			copyName, sidecarName := splitAside1639(t, fx)
			if h := fileHash1594(t, filepath.Join(asideDir1639(fx), copyName)); h != old {
				t.Errorf("the moved copy hashes %s, want the old copy's %s", h, old)
			}
			if b, err := os.ReadFile(filepath.Join(asideDir1639(fx), sidecarName)); err != nil || string(b) != sidecar1639 {
				t.Errorf("the moved sidecar reads %q (%v), want what the set's directory held", b, err)
			}
			if info, err := os.Stat(asideDir1639(fx)); err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf(".aside is %v (%v), want a 0700 directory", info, err)
			}
			if got := lifecycle.State(stateOf662(t, fx.journal, fx.artifact)); got != lifecycle.Discovered {
				t.Fatalf("%s is %s after the move, want DISCOVERED (the ordinary retry)", fx.artifact, got)
			}

			if kind != "copy-damaged" {
				return
			}
			fx.svc.RunCycle(ctx)
			if got := lifecycle.State(stateOf662(t, fx.journal, fx.artifact)); !durable(got) {
				t.Fatalf("%s is %s after the next cycle (%s), want the fresh copy in a durable state", fx.artifact, got, failureReason662(t, fx.svc, fx.artifact))
			}
			remote := mustRecord662(t, fx).RemotePath
			if h := fileHash1594(t, fx.final); !strings.EqualFold(h, fx.tr.hash(fx.tr.objects[remote])) {
				t.Errorf("the fresh copy at %s does not match the remote object", fx.final)
			}
			if h := fileHash1594(t, filepath.Join(asideDir1639(fx), copyName)); h != old {
				t.Errorf("the cycle changed the moved copy")
			}
		})
	}
}

func TestTheMoveIsOnlyMadeWithTheAcknowledgement_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "copy-damaged")
	withSidecar1639(t, fx)
	err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", RetryOptions{})
	if r, ok := AsRetryRefusal(err); !ok || r.Code != RefusalRetryOwnCopyMismatch {
		t.Fatalf("retry without the acknowledgement = %v, want %s", err, RefusalRetryOwnCopyMismatch)
	}
	if names := asideEntries1639(t, fx); len(names) != 0 {
		t.Errorf("a retry without the acknowledgement moved %v aside", names)
	}
	if _, err := os.Stat(fx.final); err != nil {
		t.Errorf("the copy left %s without the acknowledgement: %v", fx.final, err)
	}
}

func TestTheMismatchRefusalOffersTheAcknowledgement_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "remote-rewritten")
	r := r1611(fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", RetryOptions{}))
	if r.Code != RefusalRetryOwnCopyMismatch || r.OverridableWith != AckMoveCopyAside {
		t.Errorf("refusal = %s overridable with %q, want %s overridable with %q", r.Code, r.OverridableWith, RefusalRetryOwnCopyMismatch, AckMoveCopyAside)
	}
	for _, want := range []string{"--move-copy-aside", asideDir1639(fx)} {
		if !strings.Contains(r.Sentence, want) {
			t.Errorf("the sentence does not name %q: %s", want, r.Sentence)
		}
	}

	gone := ownCopySourceGone(t, false)
	u := r1611(gone.svc.RetryFailedIngestion(context.Background(), gone.artifact, "", RetryOptions{}))
	if u.Code != RefusalRetryOwnCopyUnverified || u.OverridableWith != "" {
		t.Errorf("the unverified refusal = %s overridable with %q, want %s with nothing to override it", u.Code, u.OverridableWith, RefusalRetryOwnCopyUnverified)
	}
}

func TestTheAcknowledgementIsRefusedWhenTheCopyIsTheOnlyOne_1639(t *testing.T) {
	fx := ownCopySourceGone(t, false)
	sidecar := withSidecar1639(t, fx)
	before := fileHash1594(t, fx.final)
	err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", moveAside1639())
	if r, ok := AsRetryRefusal(err); !ok || r.Code != RefusalRetryOwnCopyUnverified {
		t.Fatalf("retry with the acknowledgement and the source gone = %v, want %s", err, RefusalRetryOwnCopyUnverified)
	}
	if h := fileHash1594(t, fx.final); h != before {
		t.Errorf("the only copy at %s changed", fx.final)
	}
	if _, err := os.Stat(sidecar); err != nil {
		t.Errorf("the sidecar left %s: %v", sidecar, err)
	}
	if names := asideEntries1639(t, fx); len(names) != 0 {
		t.Errorf("the only copy of a gone source was moved aside: %v", names)
	}
	if got := lifecycle.State(stateOf662(t, fx.journal, fx.artifact)); got != lifecycle.Failed {
		t.Errorf("%s is %s, want FAILED untouched", fx.artifact, got)
	}
}

func TestTheAcknowledgementMovesNothingWhenNothingWasCompared_1639(t *testing.T) {
	for _, tc := range []string{"remote checksum fails", "copy unreadable"} {
		t.Run(tc, func(t *testing.T) {
			fx := newDeadEndFixture(t, true)
			walkToFailed662(t, fx)
			if tc == "remote checksum fails" {
				fx.tr.remoteHashErr = transport.NewError(transport.Transient, "remote_hash", errors.New("the host did not answer"))
			} else {
				if os.Geteuid() == 0 {
					t.Skip("root reads a mode 0 file")
				}
				if err := os.Chmod(fx.final, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(fx.final, 0o644) })
			}
			if err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", moveAside1639()); err != nil {
				t.Fatalf("RetryFailedIngestion: %v", err)
			}
			if _, err := os.Lstat(fx.final); err != nil {
				t.Errorf("the copy left %s although nothing showed it differs: %v", fx.final, err)
			}
			if names := asideEntries1639(t, fx); len(names) != 0 {
				t.Errorf("moved %v aside although nothing showed the copy differs from the source", names)
			}
		})
	}
}

func TestTheMoveWritesAnActivityEventNamingTheAsidePath_1639(t *testing.T) {
	for kind, found := range map[string]string{"remote-rewritten": "source_changed", "copy-damaged": "copy_damaged"} {
		t.Run(kind, func(t *testing.T) {
			fx := ownCopyMismatch1611(t, kind)
			withSidecar1639(t, fx)
			var stream bytes.Buffer
			fx.svc.Logger = obs.New(&stream, obs.LevelInfo)
			info, err := os.Stat(fx.final)
			if err != nil {
				t.Fatal(err)
			}
			recorded := mustRecord662(t, fx).LocalHash

			if err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "operator says move it", moveAside1639()); err != nil {
				t.Fatalf("retry with the acknowledgement: %v", err)
			}
			copyName, _ := splitAside1639(t, fx)
			var event map[string]any
			for _, line := range strings.Split(strings.TrimSpace(stream.String()), "\n") {
				var e map[string]any
				if json.Unmarshal([]byte(line), &e) == nil && e["event"] == "own_copy_moved_aside" {
					event = e
				}
			}
			if event == nil {
				t.Fatalf("no own_copy_moved_aside event in the stream:\n%s", stream.String())
			}
			want := map[string]any{
				"level":         "WARN",
				"artifact":      fx.artifact.String(),
				"aside_path":    filepath.Join(asideDir1639(fx), copyName),
				"bytes":         float64(info.Size()),
				"recorded_hash": recorded,
				"found":         found,
				"note":          "operator says move it",
			}
			for k, v := range want {
				if event[k] != v {
					t.Errorf("event %s = %v, want %v", k, event[k], v)
				}
			}
		})
	}
}

func TestAFailedMoveLeavesEverythingInPlace_1639(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	fx := ownCopyMismatch1611(t, "copy-damaged")
	sidecar := withSidecar1639(t, fx)
	if err := os.Mkdir(asideDir1639(fx), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(asideDir1639(fx), 0o700) })
	before := fileHash1594(t, fx.final)
	row := mustRecord662(t, fx)

	err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", moveAside1639())
	if err == nil {
		t.Fatal("the move into a directory nothing may write to succeeded")
	}
	if _, ok := AsRetryRefusal(err); ok {
		t.Errorf("a failed rename came back as a refusal (%v), want the error itself", err)
	}
	if h := fileHash1594(t, fx.final); h != before {
		t.Errorf("the copy at %s changed", fx.final)
	}
	if b, err := os.ReadFile(sidecar); err != nil || string(b) != sidecar1639 {
		t.Errorf("the sidecar at %s is %q (%v), want it in place", sidecar, b, err)
	}
	if names := asideEntries1639(t, fx); len(names) != 0 {
		t.Errorf("a failed move left %v in .aside", names)
	}
	if now := mustRecord662(t, fx); now.State != row.State || now.LocalPath != row.LocalPath {
		t.Errorf("a failed move wrote to the row: %s %s, want %s %s", now.State, now.LocalPath, row.State, row.LocalPath)
	}
}

func TestAMoveNeverOverwritesAnEarlierAsideFile_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "copy-damaged")
	earlier := filepath.Join(asideDir1639(fx), fx.artifact.Name+"."+epoch.UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(asideDir1639(fx), 0o700); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, earlier, "an earlier move of the same name in the same second")
	old := fileHash1594(t, fx.final)

	if err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", moveAside1639()); err != nil {
		t.Fatalf("retry with the acknowledgement: %v", err)
	}
	if b, err := os.ReadFile(earlier); err != nil || string(b) != "an earlier move of the same name in the same second" {
		t.Errorf("the earlier aside file reads %q (%v), want it untouched", b, err)
	}
	var moved bool
	for _, n := range asideEntries1639(t, fx) {
		p := filepath.Join(asideDir1639(fx), n)
		if p != earlier && fileHash1594(t, p) == old {
			moved = true
		}
	}
	if !moved {
		t.Errorf("the copy is not in .aside under a name of its own: %v", asideEntries1639(t, fx))
	}
}

func TestAsideFilesSurviveACatalogRebuildAStagingSweepAndARetentionPass_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "copy-damaged")
	withSidecar1639(t, fx)
	ctx := context.Background()
	if err := fx.svc.RetryFailedIngestion(ctx, fx.artifact, "", moveAside1639()); err != nil {
		t.Fatalf("retry with the acknowledgement: %v", err)
	}
	fx.svc.RunCycle(ctx)
	copyName, sidecarName := splitAside1639(t, fx)
	hashes := map[string]string{}
	for _, n := range []string{copyName, sidecarName} {
		hashes[n] = fileHash1594(t, filepath.Join(asideDir1639(fx), n))
	}
	old := time.Now().Add(-365 * 24 * time.Hour)
	for _, p := range []string{asideDir1639(fx), filepath.Join(asideDir1639(fx), copyName), filepath.Join(asideDir1639(fx), sidecarName)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := fx.svc.RebuildCatalog(ctx, fx.artifact.Set, false); err != nil {
		t.Fatalf("RebuildCatalog: %v", err)
	}
	_, bs, ok := fx.svc.backupSetConfigFor(fx.artifact.Set)
	if !ok {
		t.Fatal("the fixture's set is not configured")
	}
	fx.svc.RecoveryStagingRoot = fx.localDir
	fx.svc.Config.Assurance.StagingTTL = time.Nanosecond
	fx.svc.sweepRecoveryStaging(ctx, bs)
	if _, err := fx.svc.PruneApply(ctx, fx.artifact.Set); err != nil {
		t.Fatalf("PruneApply: %v", err)
	}

	for n, h := range hashes {
		p := filepath.Join(asideDir1639(fx), n)
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s did not survive: %v", p, err)
			continue
		}
		if got := fileHash1594(t, p); got != h {
			t.Errorf("%s changed", p)
		}
	}
}

func TestTheAsideFilesAreListedAndRemovedOneByOne_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "copy-damaged")
	withSidecar1639(t, fx)
	ctx := context.Background()

	empty, err := fx.svc.ListAsideFiles(ctx, fx.artifact.Set)
	if err != nil || len(empty) != 0 {
		t.Fatalf("a set with nothing aside lists %v (%v), want nothing and no error", empty, err)
	}
	if err := fx.svc.RetryFailedIngestion(ctx, fx.artifact, "", moveAside1639()); err != nil {
		t.Fatalf("retry with the acknowledgement: %v", err)
	}
	copyName, sidecarName := splitAside1639(t, fx)
	listed, err := fx.svc.ListAsideFiles(ctx, fx.artifact.Set)
	if err != nil {
		t.Fatalf("ListAsideFiles: %v", err)
	}
	byName := map[string]AsideFile{}
	for _, f := range listed {
		byName[f.Name] = f
	}
	for _, n := range []string{copyName, sidecarName} {
		f, ok := byName[n]
		if !ok {
			t.Errorf("%s is not listed: %+v", n, listed)
			continue
		}
		info, err := os.Stat(filepath.Join(asideDir1639(fx), n))
		if err != nil {
			t.Fatal(err)
		}
		if f.Path != filepath.Join(asideDir1639(fx), n) || f.Bytes != info.Size() || f.Set != fx.artifact.Set || f.MovedAt.IsZero() {
			t.Errorf("%s is listed as %+v", n, f)
		}
	}
	if len(listed) != 2 {
		t.Errorf("listed %d files, want 2", len(listed))
	}

	outside := filepath.Join(fx.localDir, "keep-me")
	mustWriteFile(t, outside, "not aside")
	if err := os.Symlink(outside, filepath.Join(asideDir1639(fx), "link")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", ".", "..", "../keep-me", "a/b", "link", fx.artifact.Name + "\x00"} {
		if err := fx.svc.RemoveAsideFile(ctx, fx.artifact.Set, bad); err == nil {
			t.Errorf("RemoveAsideFile(%q) succeeded, want a refusal", bad)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("a refused removal reached %s: %v", outside, err)
	}
	if err := fx.svc.RemoveAsideFile(ctx, fx.artifact.Set, "never-moved"); !errors.Is(err, ErrAsideFileNotFound) {
		t.Errorf("removing a name that is not there = %v, want ErrAsideFileNotFound", err)
	}
	if err := fx.svc.RemoveAsideFile(ctx, fx.artifact.Set, copyName); err != nil {
		t.Fatalf("RemoveAsideFile(%s): %v", copyName, err)
	}
	if _, err := os.Stat(filepath.Join(asideDir1639(fx), copyName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s is still there after the removal (%v)", copyName, err)
	}
	if _, err := os.Stat(filepath.Join(asideDir1639(fx), sidecarName)); err != nil {
		t.Errorf("removing the copy took the sidecar too: %v", err)
	}

	if _, err := fx.svc.ListAsideFiles(ctx, mustSetID(t, "production", "not-configured")); err == nil {
		t.Error("listing an unconfigured set succeeded")
	}
}

func TestASidecarThatWillNotMovePutsTheCopyBack_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "copy-damaged")
	sidecar := withSidecar1639(t, fx)
	before := fileHash1594(t, fx.final)
	calls := 0
	renameFile = func(from, to string) error {
		calls++
		if calls == 2 {
			return errors.New("the disk said no")
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { renameFile = os.Rename })

	err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", moveAside1639())
	if err == nil || !strings.Contains(err.Error(), "the disk said no") {
		t.Fatalf("retry = %v, want the sidecar's rename error", err)
	}
	if h := fileHash1594(t, fx.final); h != before {
		t.Errorf("the copy is not back at %s", fx.final)
	}
	if b, err := os.ReadFile(sidecar); err != nil || string(b) != sidecar1639 {
		t.Errorf("the sidecar at %s is %q (%v), want it in place", sidecar, b, err)
	}
	if names := asideEntries1639(t, fx); len(names) != 0 {
		t.Errorf("a half-made move left %v in .aside", names)
	}
	if got := lifecycle.State(stateOf662(t, fx.journal, fx.artifact)); got != lifecycle.Failed {
		t.Errorf("%s is %s after a failed move, want FAILED", fx.artifact, got)
	}
}

func TestAnAsideThatIsNotADirectoryOfItsOwnIsRefused_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "copy-damaged")
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, asideDir1639(fx)); err != nil {
		t.Fatal(err)
	}
	before := fileHash1594(t, fx.final)
	if err := fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", moveAside1639()); err == nil {
		t.Fatal("the move followed .aside out of the set's directory")
	}
	if h := fileHash1594(t, fx.final); h != before {
		t.Errorf("the copy left %s", fx.final)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("the move wrote %d entries through the link", len(entries))
	}
	mustWriteFile(t, filepath.Join(elsewhere, "victim"), "not aside")
	if _, err := fx.svc.ListAsideFiles(context.Background(), fx.artifact.Set); err == nil {
		t.Error("the list read through the link")
	}
	if err := fx.svc.RemoveAsideFile(context.Background(), fx.artifact.Set, "victim"); err == nil {
		t.Error("the removal went through the link")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "victim")); err != nil {
		t.Errorf("the file behind the link is gone: %v", err)
	}
}

type remoteHashHook1639 struct {
	transport.Transport
	once func()
}

func (h *remoteHashHook1639) RemoteHash(ctx context.Context, source transport.Source, remotePath string, algorithm transport.HashAlgorithm) (string, error) {
	if f := h.once; f != nil {
		h.once = nil
		f()
	}
	return h.Transport.RemoteHash(ctx, source, remotePath, algorithm)
}

func TestAStaleMoveAsideNeverTakesTheCopyACycleFetchedSince_1639(t *testing.T) {
	fx := ownCopyMismatch1611(t, "copy-damaged")
	withSidecar1639(t, fx)
	ctx := context.Background()
	old := fileHash1594(t, fx.final)
	hook := &remoteHashHook1639{Transport: fx.svc.Transport}
	fx.svc.Transport = hook
	hook.once = func() {
		if err := fx.svc.RetryFailedIngestion(ctx, fx.artifact, "the first click", moveAside1639()); err != nil {
			t.Fatalf("the first retry: %v", err)
		}
		fx.svc.RunCycle(ctx)
		if got := lifecycle.State(stateOf662(t, fx.journal, fx.artifact)); !durable(got) {
			t.Fatalf("%s is %s after the first retry and a cycle, want the fresh copy durable", fx.artifact, got)
		}
	}

	if err := fx.svc.RetryFailedIngestion(ctx, fx.artifact, "the second click", moveAside1639()); err == nil {
		t.Errorf("the second retry, compared against the copy the first one moved, succeeded")
	}

	remote := mustRecord662(t, fx).RemotePath
	if h, _, err := (*localread.Reader)(nil).SHA256(ctx, localread.OpTransfer, fx.final); err != nil || !strings.EqualFold(h, fx.tr.hash(fx.tr.objects[remote])) {
		t.Errorf("the fresh durable copy is no longer at %s (%v): the second retry moved it aside", fx.final, err)
	}
	for _, n := range asideEntries1639(t, fx) {
		if strings.Contains(n, ".manifest.json.") {
			continue
		}
		if h := fileHash1594(t, filepath.Join(asideDir1639(fx), n)); h != old {
			t.Errorf(".aside holds %s, which is not the copy the operator moved aside", n)
		}
	}
}

func TestTheSourceChangedRefusalPromisesNoFreshCopy_1639(t *testing.T) {
	for _, kind := range []string{"remote-rewritten", "copy-damaged"} {
		t.Run(kind, func(t *testing.T) {
			fx := ownCopyMismatch1611(t, kind)
			sentence := r1611(fx.svc.RetryFailedIngestion(context.Background(), fx.artifact, "", RetryOptions{})).Sentence
			promises := strings.Contains(sentence, "fetches a new copy") || strings.Contains(sentence, "fetches a fresh copy")
			names := strings.Contains(sentence, "size recorded when it was discovered")
			switch {
			case kind == "remote-rewritten" && (promises || !names):
				t.Errorf("the source changed after discovery, so the next attempt is checked against the size recorded then; the sentence has to say so and promise no fresh copy: %q", sentence)
			case kind == "copy-damaged" && !promises:
				t.Errorf("with the source unchanged the next attempt does fetch a new copy, and the sentence no longer says so: %q", sentence)
			}
		})
	}
}
