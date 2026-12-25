package revalidate

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/reconcile"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

func TestSelectDue_ChangedSinceVerificationComesFirstEvenWhenNotDue_1821(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	longAgo := now.Add(-300 * time.Hour)
	later := now.Add(48 * time.Hour)
	overdue := copyDue(t, "overdue.dump", "COMPLETE", &longAgo, now)
	alsoOverdue := copyDue(t, "also-overdue.dump", "COMPLETE", timePtr(now.Add(-200*time.Hour)), now)
	notDue := copyDue(t, "touched.dump", "COMPLETE", &later, now)
	records := []state.Record{overdue, alsoOverdue, notDue}
	cfg := scrubCfg
	cfg.MaxPerCycle = 2

	got := SelectDueChangedFirst(records, cfg, now, map[model.ArtifactID]time.Time{notDue.Artifact: now.Add(-time.Hour)})

	if len(got) != 2 || got[0].Artifact != notDue.Artifact || got[1].Artifact != overdue.Artifact {
		t.Fatalf("selection = %v, want the changed copy first and then the most overdue, bounded to 2", names(got))
	}
}

func TestSelectDue_ChangedCopiesKeepTheirOrderOfChange_1821(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := copyDue(t, "a.dump", "COMMITTED", nil, now)
	b := copyDue(t, "b.dump", "COMMITTED", nil, now)
	c := copyDue(t, "c.dump", "COMMITTED", nil, now)
	changed := map[model.ArtifactID]time.Time{
		a.Artifact: now.Add(-1 * time.Hour), b.Artifact: now.Add(-3 * time.Hour), c.Artifact: now.Add(-2 * time.Hour),
	}
	got := SelectDueChangedFirst([]state.Record{a, b, c}, scrubCfg, now, changed)
	if len(got) != 3 || got[0].Artifact != b.Artifact || got[1].Artifact != c.Artifact || got[2].Artifact != a.Artifact {
		t.Fatalf("order = %v, want b, c, a (earliest change first)", names(got))
	}
}

func TestSelectDue_AChangedCopyInAnIneligibleStateIsNotPulledIn_1821(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	quarantined := copyDue(t, "q.dump", "QUARANTINED", nil, now)
	got := SelectDueChangedFirst([]state.Record{quarantined}, scrubCfg, now, map[model.ArtifactID]time.Time{quarantined.Artifact: now})
	if len(got) != 0 {
		t.Fatalf("a quarantined artifact was selected: %v", names(got))
	}
}

func names(rs []state.Record) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Artifact.Name
	}
	return out
}

type hookFS struct {
	onFirst func(path string)
}

type hookFile struct {
	*os.File
	fn     func()
	called bool
}

func (f *hookFile) Read(p []byte) (int, error) {
	if !f.called {
		f.called = true
		f.fn()
	}
	return f.File.Read(p)
}

func (h *hookFS) Open(path string) (localread.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &hookFile{File: f, fn: func() {
		if h.onFirst != nil {
			h.onFirst(path)
		}
	}}, nil
}

func (h *hookFS) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

type scrubRig struct {
	journal  *state.Journal
	artifact model.ArtifactID
	path     string
	content  []byte
	now      time.Time
	fs       *hookFS
	deps     Deps
}

func newScrubRig(t *testing.T, name string) *scrubRig {
	t.Helper()
	j := openJournal(t)
	a := artifactNamed(t, name)
	content := make([]byte, 128<<10)
	for i := range content {
		content[i] = byte(i * 13)
	}
	path := commitArtifactWithPlacement(t, j, a, content, time.Now().UTC().Add(-90*24*time.Hour))
	past := time.Now().Add(-96 * time.Hour)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	r := &scrubRig{journal: j, artifact: a, path: path, content: content, now: time.Now().UTC().Add(time.Hour), fs: &hookFS{}}
	r.deps = Deps{
		Journal: j, Now: func() time.Time { return r.now },
		Reads:  localread.New(localread.Options{FS: r.fs}),
		Bounds: Bounds{Rand: func() float64 { return 0 }},
	}
	return r
}

func (r *scrubRig) row(t *testing.T) state.LocalContentCheck {
	t.Helper()
	row, found, err := r.journal.LocalContentCheck(context.Background(), r.artifact, r.path)
	if err != nil || !found {
		t.Fatalf("no local content check for %s: found=%v err=%v", r.artifact, found, err)
	}
	return row
}

func (r *scrubRig) baseline(t *testing.T) {
	t.Helper()
	info, err := os.Stat(r.path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if err := r.journal.RecordLocalContentCheck(context.Background(), state.LocalContentCheck{
		Artifact: r.artifact, Path: r.path, Identity: state.IdentityOf(info), HashAlg: "sha256", Hash: sha256Hex(r.content),
	}); err != nil {
		t.Fatalf("baseline: %v", err)
	}
}

func TestRun_AScrubPassRecordsTheIdentityItReadAndClearsTheChangeMark_1821(t *testing.T) {
	ctx := context.Background()
	r := newScrubRig(t, "changed.dump")
	r.baseline(t)
	later := time.Now().Add(-time.Hour)
	if err := os.Chtimes(r.path, later, later); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	info, _ := os.Stat(r.path)
	base := r.row(t)
	if err := r.journal.MarkLocalContentChanged(ctx, r.artifact, r.path, state.IdentityOf(info), r.now.Add(-30*time.Minute)); err != nil {
		t.Fatalf("mark: %v", err)
	}

	report, err := Run(ctx, r.deps, r.artifact.Set, scrubCfg)
	if err != nil || len(report.Errors) != 0 {
		t.Fatalf("Run: err=%v errors=%v", err, report.Errors)
	}
	if report.Selected != 1 {
		t.Fatalf("a changed copy that was not due was not selected: Selected=%d", report.Selected)
	}

	row := r.row(t)
	if row.ChangedAt != nil {
		t.Errorf("a passing content check left the copy marked changed since %v", row.ChangedAt)
	}
	if !row.ContentVerifiedAt.Equal(r.now) {
		t.Errorf("ContentVerifiedAt = %v, want %v", row.ContentVerifiedAt, r.now)
	}
	if row.Identity != state.IdentityOf(info) || row.Generation <= base.Generation {
		t.Errorf("the pass did not record the identity it read: %+v", row)
	}
}

func TestRun_AScrubOfACopyNobodyBaselinedStillLeavesAVerifiedRow_1821(t *testing.T) {
	r := newScrubRig(t, "fresh.dump")

	if _, err := Run(context.Background(), r.deps, r.artifact.Set, scrubCfg); err != nil {
		t.Fatalf("Run: %v", err)
	}

	row := r.row(t)
	if !row.ContentVerifiedAt.Equal(r.now) || row.Hash != sha256Hex(r.content) {
		t.Errorf("the scrub of a copy with no baseline recorded %+v", row)
	}
	oldest, found, err := r.journal.OldestContentVerifiedAt(context.Background(), r.artifact.Set)
	if err != nil || !found || !oldest.Equal(r.now) {
		t.Errorf("OldestContentVerifiedAt = %v found=%v err=%v, want %v", oldest, found, err, r.now)
	}
}

func TestRun_AFileReplacedWhileTheScrubReadsItIsNotCalledVerified_1821(t *testing.T) {
	ctx := context.Background()
	r := newScrubRig(t, "swapped.dump")
	r.baseline(t)
	r.fs.onFirst = func(path string) {
		replacement := filepath.Join(filepath.Dir(path), "replacement")
		if err := os.WriteFile(replacement, r.content, 0o600); err != nil {
			t.Errorf("replacement: %v", err)
			return
		}
		if err := os.Rename(replacement, path); err != nil {
			t.Errorf("rename: %v", err)
		}
	}

	report, err := Run(ctx, r.deps, r.artifact.Set, scrubCfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	row := r.row(t)
	if !row.ContentVerifiedAt.IsZero() {
		t.Errorf("the scrub read the old file, the path now holds a new one, and the copy was called verified at %v", row.ContentVerifiedAt)
	}
	if row.ChangedAt == nil {
		t.Error("a path replaced during the read was not queued for another check")
	}
	for _, f := range report.Findings {
		if f.Artifact == r.artifact && (f.To != f.From || (f.Checked && !f.Passed)) {
			t.Errorf("a replacement mid-read quarantined or failed the artifact: %+v", f)
		}
	}
	rec, _ := r.journal.Get(ctx, r.artifact)
	p, _ := rec.LocalPlacement()
	if p.AssuranceState == state.AssurancePassed && p.ContentVerifiedAt != nil {
		t.Errorf("the placement was recorded as content verified at %v", p.ContentVerifiedAt)
	}
}

func TestRun_BitFlipPreservedMetadataCaughtByScrubWithinCadence(t *testing.T) {
	ctx := context.Background()
	r := newScrubRig(t, "rot.dump")
	r.deps.Reads = localread.New(localread.Options{FS: bareStatFS{}})
	reconcileDeps := reconcile.Deps{
		Journal:   r.journal,
		Transport: noRemote{},
		Now:       func() time.Time { return r.now },
		Reads:     r.deps.Reads,
	}
	set := r.artifact.Set
	source := transport.Source{ID: "production", Type: "sftp", Host: "nas.example", Root: "/backups"}

	if _, err := reconcile.Reconcile(ctx, reconcileDeps, source, set); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if _, err := Run(ctx, r.deps, set, scrubCfg); err != nil {
		t.Fatalf("first scrub: %v", err)
	}
	cadence := scrubCfg.Interval.Duration()

	before, _ := os.Stat(r.path)
	flipped := append([]byte(nil), r.content...)
	flipped[len(flipped)/2] ^= 0x01
	if err := os.WriteFile(r.path, flipped, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chtimes(r.path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	r.now = r.now.Add(cadence / 4)
	report, err := reconcile.Reconcile(ctx, reconcileDeps, source, set)
	if err != nil {
		t.Fatalf("reconcile after the flip: %v", err)
	}
	for _, f := range report.Findings {
		if f.Changed() {
			t.Fatalf("reconcile reported silent rot it has no way to see without reading: %+v", f)
		}
	}
	if scrub, _ := Run(ctx, r.deps, set, scrubCfg); len(scrub.Findings) != 0 && scrub.Findings[0].Checked {
		t.Fatalf("the scrub read the copy a quarter of a cadence after its last pass: %+v", scrub.Findings[0])
	}

	r.now = r.now.Add(cadence)
	scrub, err := Run(ctx, r.deps, set, scrubCfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(scrub.Findings) != 1 || scrub.Findings[0].Passed || scrub.Findings[0].To == scrub.Findings[0].From {
		t.Fatalf("the scrub did not catch the flipped byte within one cadence: %+v", scrub.Findings)
	}
}

type bareInfo struct{ fs.FileInfo }

func (bareInfo) Sys() any { return nil }

type bareStatFS struct{}

func (bareStatFS) Open(path string) (localread.File, error) { return os.Open(path) }
func (bareStatFS) Stat(path string) (fs.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return bareInfo{info}, nil
}

type noRemote struct{}

func (noRemote) List(context.Context, transport.Source) ([]transport.RemoteArtifact, error) {
	return nil, nil
}
func (noRemote) Stat(context.Context, transport.Source, string) (transport.RemoteArtifact, error) {
	return transport.RemoteArtifact{}, transport.NewError(transport.NotFound, "stat", os.ErrNotExist)
}
func (noRemote) CopyToLocal(context.Context, transport.Source, string, string) (transport.TransferResult, error) {
	return transport.TransferResult{}, os.ErrInvalid
}
func (noRemote) RemoteHash(context.Context, transport.Source, string, transport.HashAlgorithm) (string, error) {
	return "", os.ErrInvalid
}
func (noRemote) DeleteRemote(context.Context, transport.Source, string) error { return os.ErrInvalid }
