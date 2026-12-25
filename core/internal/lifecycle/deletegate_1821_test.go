package lifecycle

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/state"
)

func TestRemoteDelete_StillHashesWholeFileBeforeDelete(t *testing.T) {
	j := openTestJournal(t)
	ctx := context.Background()
	artifact := mustID(t)
	localPath, sum := writeLocalFile(t, 4096)
	size := int64(4096)

	discoverAndAdvance(t, j, artifact, testRemotePath, state.RemoteIdentity{Size: &size}, localPath,
		&state.TransferResult{BytesTransferred: size}, &state.HashUpdate{Alg: "sha256", Hash: sum}, Committed)

	before, err := os.Stat(localPath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	data[2048] ^= 0x01
	if err := os.WriteFile(localPath, data, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chtimes(localPath, before.ModTime(), before.ModTime()); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	after, _ := os.Stat(localPath)
	if err := j.RecordLocalContentCheck(ctx, state.LocalContentCheck{
		Artifact: artifact, Path: localPath, Identity: state.IdentityOf(after), HashAlg: "sha256", Hash: sum,
	}); err != nil {
		t.Fatalf("RecordLocalContentCheck: %v", err)
	}

	tp := &deleteTransport{}
	_, err = DeleteRemote(ctx, Deps{Journal: j, Transport: tp}, DeleteRemoteRequest{
		CompletionStrategy: "rename", Artifact: artifact, AttemptKey: "attempt-1",
	})

	refusal := requireRefusal(t, err, "local file")
	if !strings.Contains(refusal.Reason, "hash") {
		t.Errorf("the refusal is not about the content hash: %s", refusal.Reason)
	}
	if tp.deleteCalls != 0 {
		t.Fatalf("a copy whose metadata matched what reconcile recorded, and whose bytes are wrong, reached transport.DeleteRemote %d times", tp.deleteCalls)
	}
}
