package state

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
)

const scrubMeLocation = "/backups/postgres-primary/scrub-me.dump"

var identityAt = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

func baseIdentity() FileIdentity {
	return FileIdentity{Dev: 64769, Inode: 5001, Size: 4096, MtimeNS: identityAt.Add(-48 * time.Hour).UnixNano(), CtimeNS: identityAt.Add(-48 * time.Hour).UnixNano()}
}

func TestLocalContentCheck_NothingIsRecordedUntilSomebodyRecordsIt_1821(t *testing.T) {
	j, a := scrubFixture(t)
	if _, found, err := j.LocalContentCheck(context.Background(), a, scrubMeLocation); err != nil || found {
		t.Fatalf("LocalContentCheck on a fresh journal: found=%v err=%v, want not found", found, err)
	}
}

func TestLocalContentCheck_ABaselineCarriesNoContentClaim_1821(t *testing.T) {
	ctx := context.Background()
	j, a := scrubFixture(t)

	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{
		Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123",
	}); err != nil {
		t.Fatalf("RecordLocalContentCheck: %v", err)
	}
	got, found, err := j.LocalContentCheck(ctx, a, scrubMeLocation)
	if err != nil || !found {
		t.Fatalf("LocalContentCheck: found=%v err=%v", found, err)
	}
	if got.Identity != baseIdentity() || got.Hash != "abc123" || got.HashAlg != "sha256" {
		t.Errorf("round trip lost the identity or the hash: %+v", got)
	}
	if !got.ContentVerifiedAt.IsZero() {
		t.Errorf("a stat baseline claims the content was verified at %v", got.ContentVerifiedAt)
	}
	if got.Generation != 1 || got.ChangedAt != nil {
		t.Errorf("generation=%d changed=%v, want 1 and nil", got.Generation, got.ChangedAt)
	}
}

func TestLocalContentCheck_AStaleWriterIsRefused_1821(t *testing.T) {
	ctx := context.Background()
	j, a := scrubFixture(t)
	first := LocalContentCheck{Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123"}
	if err := j.RecordLocalContentCheck(ctx, first); err != nil {
		t.Fatalf("first: %v", err)
	}
	changed := baseIdentity()
	changed.MtimeNS += 5
	if err := j.MarkLocalContentChanged(ctx, a, scrubMeLocation, changed, identityAt); err != nil {
		t.Fatalf("MarkLocalContentChanged: %v", err)
	}

	scrubbed := first
	scrubbed.Generation = 1
	scrubbed.ContentVerifiedAt = identityAt.Add(time.Hour)
	err := j.RecordLocalContentCheck(ctx, scrubbed)
	if !errors.Is(err, ErrLocalCheckSuperseded) {
		t.Fatalf("a scrub that read the old generation wrote its verdict anyway: err=%v", err)
	}
	got, _, _ := j.LocalContentCheck(ctx, a, scrubMeLocation)
	if got.ChangedAt == nil || !got.ContentVerifiedAt.IsZero() {
		t.Errorf("the refused write still moved the row: %+v", got)
	}
}

func TestLocalContentCheck_APassClearsTheChangeMarkAndKeepsTheNewIdentity_1821(t *testing.T) {
	ctx := context.Background()
	j, a := scrubFixture(t)
	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123"}); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	touched := baseIdentity()
	touched.MtimeNS += int64(time.Hour)
	touched.CtimeNS += int64(time.Hour)
	if err := j.MarkLocalContentChanged(ctx, a, scrubMeLocation, touched, identityAt); err != nil {
		t.Fatalf("mark: %v", err)
	}
	marked, _, _ := j.LocalContentCheck(ctx, a, scrubMeLocation)
	if marked.ChangedAt == nil || marked.Identity != touched {
		t.Fatalf("mark did not stick: %+v", marked)
	}

	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{
		Artifact: a, Path: scrubMeLocation, Identity: touched, HashAlg: "sha256", Hash: "abc123",
		ContentVerifiedAt: identityAt.Add(24 * time.Hour), Generation: marked.Generation,
	}); err != nil {
		t.Fatalf("scrub pass: %v", err)
	}
	got, _, _ := j.LocalContentCheck(ctx, a, scrubMeLocation)
	if got.ChangedAt != nil || got.ContentVerifiedAt.IsZero() {
		t.Errorf("a content pass left changed=%v verified=%v", got.ChangedAt, got.ContentVerifiedAt)
	}
}

func TestLocalContentCheck_TheCursorKeepsTheHashStateAndItsIdentity_1821(t *testing.T) {
	ctx := context.Background()
	j, a := scrubFixture(t)
	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123"}); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	hashState := bytes.Repeat([]byte{7}, 108)
	if err := j.SaveScrubCursor(ctx, a, scrubMeLocation, 1<<30, hashState, baseIdentity()); err != nil {
		t.Fatalf("SaveScrubCursor: %v", err)
	}
	got, _, _ := j.LocalContentCheck(ctx, a, scrubMeLocation)
	if got.CursorOffset != 1<<30 || !bytes.Equal(got.CursorState, hashState) || got.CursorIdentity == nil || *got.CursorIdentity != baseIdentity() {
		t.Fatalf("cursor round trip: %+v", got)
	}

	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{
		Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123",
		ContentVerifiedAt: identityAt, Generation: got.Generation,
	}); err != nil {
		t.Fatalf("finish: %v", err)
	}
	done, _, _ := j.LocalContentCheck(ctx, a, scrubMeLocation)
	if done.CursorOffset != 0 || len(done.CursorState) != 0 || done.CursorIdentity != nil {
		t.Errorf("a finished check kept its cursor: %+v", done)
	}
	if err := j.SaveScrubCursor(ctx, a, "/nowhere", 1, nil, baseIdentity()); err == nil {
		t.Error("a cursor was saved for a copy that has no row")
	}
}

func TestOldestContentVerifiedAt_ACopyNobodyVerifiedIsTheOldest_1821(t *testing.T) {
	ctx := context.Background()
	j, a := scrubFixture(t)
	set := a.Set
	if _, found, err := j.OldestContentVerifiedAt(ctx, model.BackupSetID{Source: "production", Set: "empty"}); err != nil || found {
		t.Fatalf("a set with no copies: found=%v err=%v", found, err)
	}

	oldest, found, err := j.OldestContentVerifiedAt(ctx, set)
	if err != nil || !found || !oldest.IsZero() {
		t.Fatalf("a copy with no check row: oldest=%v found=%v err=%v, want the zero time (never verified)", oldest, found, err)
	}

	verified := identityAt.Add(-72 * time.Hour)
	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{
		Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123", ContentVerifiedAt: verified,
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	oldest, found, err = j.OldestContentVerifiedAt(ctx, set)
	if err != nil || !found || !oldest.Equal(verified) {
		t.Fatalf("oldest=%v found=%v err=%v, want %v", oldest, found, err, verified)
	}
}

func TestOldestContentVerifiedAt_ACopyChangedAfterItsLastFullReadCountsAsNeverVerified_1821(t *testing.T) {
	ctx := context.Background()
	j, a := scrubFixture(t)
	verified := identityAt.Add(-72 * time.Hour)
	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{
		Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123", ContentVerifiedAt: verified,
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	changed := baseIdentity()
	changed.MtimeNS += 5
	if err := j.MarkLocalContentChanged(ctx, a, scrubMeLocation, changed, identityAt.Add(-time.Hour)); err != nil {
		t.Fatalf("mark: %v", err)
	}
	oldest, found, err := j.OldestContentVerifiedAt(ctx, a.Set)
	if err != nil || !found || !oldest.IsZero() {
		t.Fatalf("oldest=%v found=%v err=%v, want the zero time for a copy changed since its last full read", oldest, found, err)
	}
}

func TestChangedLocalCopies_OnlyTheActiveCopiesPathCounts_1821(t *testing.T) {
	ctx := context.Background()
	j, a := scrubFixture(t)
	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{Artifact: a, Path: scrubMeLocation, Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123"}); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	if err := j.RecordLocalContentCheck(ctx, LocalContentCheck{Artifact: a, Path: "/old/place/scrub-me.dump", Identity: baseIdentity(), HashAlg: "sha256", Hash: "abc123"}); err != nil {
		t.Fatalf("leftover row: %v", err)
	}
	moved := baseIdentity()
	moved.MtimeNS++
	if err := j.MarkLocalContentChanged(ctx, a, "/old/place/scrub-me.dump", moved, identityAt); err != nil {
		t.Fatalf("mark leftover: %v", err)
	}
	got, err := j.ChangedLocalCopies(ctx, a.Set)
	if err != nil || len(got) != 0 {
		t.Fatalf("a changed row for a path the copy no longer lives at queued the artifact: %v err=%v", got, err)
	}

	if err := j.MarkLocalContentChanged(ctx, a, scrubMeLocation, moved, identityAt); err != nil {
		t.Fatalf("mark: %v", err)
	}
	got, err = j.ChangedLocalCopies(ctx, a.Set)
	if err != nil || len(got) != 1 || !got[a].Equal(identityAt) {
		t.Fatalf("ChangedLocalCopies = %v err=%v, want the artifact at %v", got, err, identityAt)
	}
	if err := j.MarkLocalContentChanged(ctx, a, scrubMeLocation, moved, identityAt.Add(time.Hour)); err != nil {
		t.Fatalf("mark again: %v", err)
	}
	got, _ = j.ChangedLocalCopies(ctx, a.Set)
	if !got[a].Equal(identityAt) {
		t.Errorf("marking twice moved the queue position to %v; the earliest change must keep its place", got[a])
	}
}

func TestFileIdentity_AFilesystemWithoutInodesOrCtimeDoesNotLookChanged_1821(t *testing.T) {
	recorded := FileIdentity{Size: 10, MtimeNS: 99}
	seen := FileIdentity{Dev: 3, Inode: 4, Size: 10, MtimeNS: 99, CtimeNS: 100}
	if !recorded.Same(seen) || !seen.Same(recorded) {
		t.Error("an identity recorded without inode and ctime differs from one that has them; every file on such a mount would be queued for ever")
	}
	if recorded.Same(FileIdentity{Size: 11, MtimeNS: 99}) || recorded.Same(FileIdentity{Size: 10, MtimeNS: 98}) {
		t.Error("size and mtime must always count")
	}
	full := FileIdentity{Dev: 1, Inode: 4, Size: 10, MtimeNS: 99, CtimeNS: 100}
	if full.Same(FileIdentity{Dev: 1, Inode: 5, Size: 10, MtimeNS: 99, CtimeNS: 100}) {
		t.Error("a different inode with the same size and times is a replaced file")
	}
	if full.Same(FileIdentity{Dev: 1, Inode: 4, Size: 10, MtimeNS: 99, CtimeNS: 101}) {
		t.Error("ctime moves on a write that restores mtime, and has to count")
	}
	if !full.Same(FileIdentity{Dev: 9, Inode: 4, Size: 10, MtimeNS: 99, CtimeNS: 100}) {
		t.Error("a device number that changed after a remount made an untouched file look replaced")
	}
}

func TestMigration0024KeepsEveryRowAndAddsTheTable_1821(t *testing.T) {
	ctx := context.Background()
	db, _ := openLikeProduction(t)
	applyUpTo(t, ctx, db, 23)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO artifacts (id, source, backup_set, artifact_name, remote_path, local_path, state, discovered_at, updated_at)
		VALUES (1, 'cicd-pipeline', 'forge', 'gitea-dump.tar.gz', 'gitea-dump.tar.gz', '/local/forge/gitea-dump.tar.gz', 'COMPLETE', '2026-11-19T03:30:12Z', '2026-11-19T03:35:00Z')`); err != nil {
		t.Fatalf("insert artifact: %v", err)
	}
	known, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	for _, m := range known {
		if m.version > 23 {
			if err := applyMigration(ctx, db, m); err != nil {
				t.Fatalf("apply migration %d: %v", m.version, err)
			}
		}
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM artifacts`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("artifacts after 0024: n=%d err=%v", n, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM local_content_checks`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("local_content_checks after 0024: n=%d err=%v, want an empty table", n, err)
	}
}
