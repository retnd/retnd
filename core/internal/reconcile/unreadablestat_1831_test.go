package reconcile

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

type failingStatFS struct{ err error }

func (f failingStatFS) Open(string) (localread.File, error) { return nil, f.err }

func (f failingStatFS) Stat(string) (fs.FileInfo, error) { return nil, f.err }

func TestIssue1831_AFailedStatIsUnreadableAndAMissingFileIsNot(t *testing.T) {
	path, hash := writeLocalBytes663(t, payload662)
	rec := state.Record{
		Artifact:     testArtifact(t, "stat.dump"),
		RemotePath:   "backups/stat.dump",
		LocalPath:    path,
		State:        string(lifecycle.Complete),
		LocalHash:    hash,
		LocalHashAlg: string(transport.SHA256),
	}
	unreadable := checkLocalFinal(context.Background(), localread.New(localread.Options{FS: failingStatFS{err: errors.New("input/output error")}}), rec)
	if unreadable.Verdict != localInvalid || !unreadable.Unreadable {
		t.Errorf("a stat that failed with an input/output error was judged %+v, want invalid and unreadable so no delete and no quarantine follows from it", unreadable)
	}
	missing := checkLocalFinal(context.Background(), localread.New(localread.Options{FS: failingStatFS{err: fs.ErrNotExist}}), rec)
	if missing.Verdict != localInvalid || missing.Unreadable {
		t.Errorf("a file that is not there was judged %+v, want invalid and not unreadable", missing)
	}
}
