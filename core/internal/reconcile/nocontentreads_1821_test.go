package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

type countingFS struct {
	mu        sync.Mutex
	bytes     map[string]int64
	hideSys   bool
	statCalls int
}

type countedOSFile struct {
	*os.File
	fs   *countingFS
	path string
}

func (f *countedOSFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	f.fs.mu.Lock()
	f.fs.bytes[f.path] += int64(n)
	f.fs.mu.Unlock()
	return n, err
}

type bareInfo struct{ fs.FileInfo }

func (bareInfo) Sys() any { return nil }

func (c *countingFS) Open(path string) (localread.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &countedOSFile{File: f, fs: c, path: path}, nil
}

func (c *countingFS) Stat(path string) (fs.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.statCalls++
	c.mu.Unlock()
	if c.hideSys {
		return bareInfo{info}, nil
	}
	return info, nil
}

func (c *countingFS) total() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	var sum int64
	for _, n := range c.bytes {
		sum += n
	}
	return sum
}

func (c *countingFS) of(path string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes[path]
}

type metadataRig struct {
	journal *state.Journal
	fs      *countingFS
	deps    Deps
	set     model.BackupSetID
	paths   map[model.ArtifactID]string
	hashes  map[model.ArtifactID]string
	order   []model.ArtifactID
}

func newMetadataRig(t *testing.T, stopAt lifecycle.State, names ...string) *metadataRig {
	t.Helper()
	counting := &countingFS{bytes: map[string]int64{}}
	rig := &metadataRig{
		journal: openTestJournal(t),
		fs:      counting,
		set:     testSet(t),
		paths:   map[model.ArtifactID]string{},
		hashes:  map[model.ArtifactID]string{},
	}
	rig.deps = Deps{
		Journal:   rig.journal,
		Transport: &fakeTransport{stat: map[string]func() (transport.RemoteArtifact, error){}},
		Reads:     localread.New(localread.Options{FS: counting}),
		Now:       func() time.Time { return time.Now().Add(time.Hour) },
	}
	for _, name := range names {
		artifact := testArtifact(t, name)
		body := make([]byte, 64<<10)
		for i := range body {
			body[i] = byte(i*31 + len(name))
		}
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		past := time.Now().Add(-72 * time.Hour)
		if err := os.Chtimes(path, past, past); err != nil {
			t.Fatalf("Chtimes: %v", err)
		}
		sum := sha256.Sum256(body)
		size := int64(len(body))
		hash := hex.EncodeToString(sum[:])
		driveTo(t, rig.journal, driveParams{
			artifact: artifact, remote: state.RemoteIdentity{Size: &size}, localPath: path,
			transfer: &state.TransferResult{BytesTransferred: size}, hash: hash, stopAt: stopAt,
		})
		rig.paths[artifact] = path
		rig.hashes[artifact] = hash
		rig.order = append(rig.order, artifact)
		rig.deps.Transport.(*fakeTransport).stat["backups/"+name] = statNotFound
	}
	return rig
}

func (r *metadataRig) reconcile(t *testing.T) Report {
	t.Helper()
	report, err := Reconcile(context.Background(), r.deps, testSource, r.set)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	return report
}

func (r *metadataRig) changed(t *testing.T) map[model.ArtifactID]time.Time {
	t.Helper()
	got, err := r.journal.ChangedLocalCopies(context.Background(), r.set)
	if err != nil {
		t.Fatalf("ChangedLocalCopies: %v", err)
	}
	return got
}

func TestReconcile_NoChangeSecondPassReadsNoContent(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump", "b.dump", "c.dump")

	rig.reconcile(t)
	afterFirst := rig.fs.total()
	report := rig.reconcile(t)

	if got := rig.fs.total() - afterFirst; got != 0 {
		t.Fatalf("the second pass over files nobody touched read %d content bytes, want 0", got)
	}
	if len(report.Errors) != 0 || len(report.Findings) != 3 {
		t.Fatalf("report: %d findings, errors %v", len(report.Findings), report.Errors)
	}
	for _, f := range report.Findings {
		if f.Changed() || f.NeedsInvestigation {
			t.Errorf("an untouched copy was reported: %+v", f)
		}
	}
}

func TestReconcile_TheFirstPassAfterTheUpgradeReadsNothingAndClaimsNoVerification(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump", "b.dump")

	rig.reconcile(t)

	if got := rig.fs.total(); got != 0 {
		t.Fatalf("the first pass, with no recorded identity yet, read %d content bytes, want 0: it takes a baseline from stat", got)
	}
	for artifact, path := range rig.paths {
		row, found, err := rig.journal.LocalContentCheck(context.Background(), artifact, path)
		if err != nil || !found {
			t.Fatalf("no baseline recorded for %s: found=%v err=%v", artifact, found, err)
		}
		if !row.ContentVerifiedAt.IsZero() {
			t.Errorf("%s: a stat baseline claims the content was verified at %v", artifact, row.ContentVerifiedAt)
		}
		if row.ChangedAt != nil {
			t.Errorf("%s: a file untouched for three days was queued as changed", artifact)
		}
		if row.Hash != rig.hashes[artifact] || row.HashAlg != string(transport.SHA256) {
			t.Errorf("%s: the baseline did not keep the hash recorded at verification: %+v", artifact, row)
		}
	}
}

func TestReconcile_RemoteRetainedNoChangeReadsNoContent(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.RemoteRetained, "a.dump", "b.dump", "c.dump")

	rig.reconcile(t)
	afterFirst := rig.fs.total()
	rig.reconcile(t)

	if got := rig.fs.total() - afterFirst; got != 0 {
		t.Fatalf("the second pass over a read-only set read %d content bytes, want 0", got)
	}
}

type unreachableTransport struct{ fakeTransport }

func (u *unreachableTransport) Stat(context.Context, transport.Source, string) (transport.RemoteArtifact, error) {
	return statAmbiguousErr()
}

func TestReconcile_UnreachableSourceReadsNoContent(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.RemoteDeletePending, "a.dump", "b.dump", "c.dump")
	rig.deps.Transport = &unreachableTransport{}

	report, err := Reconcile(context.Background(), rig.deps, testSource, rig.set)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(report.Errors) != 3 {
		t.Fatalf("with every call failing Transient, want 3 per-artifact errors, got %d", len(report.Errors))
	}
	if got := rig.fs.total(); got != 0 {
		t.Fatalf("reconcile against an unreachable source read %d content bytes, want 0", got)
	}
}

func TestReconcile_SizeChangeStillQuarantinesWithoutHashing(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump", "b.dump")
	rig.reconcile(t)
	victim := rig.order[0]
	if err := os.Truncate(rig.paths[victim], 1000); err != nil {
		t.Fatalf("Truncate: %v", err)
	}

	report := rig.reconcile(t)

	var found bool
	for _, f := range report.Findings {
		if f.Artifact == victim {
			found = true
			if f.To != lifecycle.QuarantinedLost {
				t.Errorf("a truncated copy ended in %s, want %s", f.To, lifecycle.QuarantinedLost)
			}
		}
	}
	if !found {
		t.Fatal("no finding for the truncated copy")
	}
	if got := rig.fs.total(); got != 0 {
		t.Fatalf("finding a size change read %d content bytes, want 0", got)
	}
}

func TestReconcile_IdentityChangeQueuesPriorityScrub(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump", "b.dump", "c.dump")
	rig.reconcile(t)
	if got := rig.changed(t); len(got) != 0 {
		t.Fatalf("nothing was touched and %d copies are queued", len(got))
	}
	touched := rig.order[1]
	later := time.Now().Add(-time.Hour)
	if err := os.Chtimes(rig.paths[touched], later, later); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	report := rig.reconcile(t)

	queue := rig.changed(t)
	if _, queued := queue[touched]; !queued || len(queue) != 1 {
		t.Fatalf("queue after touching one file: %v, want only %s", queue, touched)
	}
	for _, f := range report.Findings {
		if f.Artifact == touched && (f.Changed() || f.To != lifecycle.Complete) {
			t.Errorf("a touched but same-size copy was condemned by reconcile: %+v", f)
		}
	}
	if got := rig.fs.of(rig.paths[touched]); got != 0 {
		t.Fatalf("reconcile read %d bytes of the touched copy, want 0: hashing it is the scrub's job", got)
	}
	rig.reconcile(t)
	if again := rig.changed(t); !again[touched].Equal(queue[touched]) {
		t.Errorf("a second pass moved the copy's place in the queue: %v then %v", queue[touched], again[touched])
	}
}

func TestReconcile_BitFlipUnderPreservedMetadataIsNotReportedByReconcile(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump")
	rig.fs.hideSys = true
	rig.reconcile(t)
	victim := rig.order[0]
	path := rig.paths[victim]

	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	data[len(data)/2] ^= 0x01
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	report := rig.reconcile(t)

	for _, f := range report.Findings {
		if f.Artifact == victim && (f.Changed() || f.NeedsInvestigation) {
			t.Errorf("reconcile reported silent rot it cannot see without reading: %+v", f)
		}
	}
	if got := rig.fs.total(); got != 0 {
		t.Fatalf("reconcile read %d content bytes", got)
	}
}

func TestReconcile_FullContentHashesEveryCopyAndSaysSoToTheScrub(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump", "b.dump")
	rig.deps.FullContent = true
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	rig.deps.Now = func() time.Time { return now }

	rig.reconcile(t)

	for artifact, path := range rig.paths {
		if got := rig.fs.of(path); got != 64<<10 {
			t.Errorf("%s: integrity mode read %d bytes, want the whole file once", artifact, got)
		}
		row, found, _ := rig.journal.LocalContentCheck(context.Background(), artifact, path)
		if !found || !row.ContentVerifiedAt.Equal(now) {
			t.Errorf("%s: a full hash did not record that the content was verified: %+v", artifact, row)
		}
	}

	victim := rig.order[0]
	data, _ := os.ReadFile(rig.paths[victim])
	data[10] ^= 0xff
	before, _ := os.Stat(rig.paths[victim])
	if err := os.WriteFile(rig.paths[victim], data, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_ = os.Chtimes(rig.paths[victim], before.ModTime(), before.ModTime())
	report := rig.reconcile(t)
	for _, f := range report.Findings {
		if f.Artifact == victim && f.To != lifecycle.QuarantinedLost {
			t.Errorf("integrity mode let a flipped bit through: %+v", f)
		}
	}
}

func TestReconcile_ARecordContradictionStillReadsTheFileAndSaysSo(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump")
	victim := rig.order[0]
	rec, err := rig.journal.Get(context.Background(), victim)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	rec.Remote.Size = new(int64)
	*rec.Remote.Size = 64 << 10
	rec.Transfer = &state.TransferResult{BytesTransferred: 0}
	rec.Remote.Hash, rec.Remote.HashAlg = rig.hashes[victim], string(transport.SHA256)

	rig.deps.Reads = localread.New(localread.Options{FS: rig.fs})
	got, err := localChecker{reads: rig.deps.Reads}.check(context.Background(), rec)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if got.Verdict != localValid || got.Reason == "" {
		t.Fatalf("a settled contradiction must stay valid and carry its reason: %+v", got)
	}
	if rig.fs.total() != 64<<10 {
		t.Errorf("settling a contradicted row read %d bytes, want the file once: that read is what decides it", rig.fs.total())
	}
}
