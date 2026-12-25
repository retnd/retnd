package reconcile

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

func TestReconcile_CleanPassStillReportsBytes(t *testing.T) {
	path, hash := writeLocalBytes663(t, payload662)
	size := int64(len(payload662))
	rec := state.Record{
		Artifact:     testArtifact(t, "clean.dump"),
		RemotePath:   "backups/clean.dump",
		LocalPath:    path,
		State:        string(lifecycle.RemoteRetained),
		Remote:       state.RemoteIdentity{Size: &size},
		Transfer:     &state.TransferResult{BytesTransferred: size},
		LocalHash:    hash,
		LocalHashAlg: string(transport.SHA256),
	}
	reads := localread.New(localread.Options{})

	got := checkLocalFinal(context.Background(), reads, rec)

	if got.Verdict != localValid {
		t.Fatalf("a clean copy was judged %s: %s", got.Verdict, got.Reason)
	}
	if n := reads.Totals()[localread.OpReconcile]; n != size {
		t.Fatalf("a pass that changed nothing still read %d bytes, counted %d", size, n)
	}
}
