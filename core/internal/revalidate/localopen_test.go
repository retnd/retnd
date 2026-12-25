//go:build unix

package revalidate

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

// Panel finding C11 for the scrub's own reader: the local hash opened the
// copy's path with a plain os.Open, so a fifo placed there blocked the call
// (and the lease, the read slot and the whole tick) for ever.
func TestHashLocalCopyOnAFifoReturnsInsteadOfBlocking_C11(t *testing.T) {
	p := filepath.Join(t.TempDir(), "artifact.dump")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("no fifos here: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := hashLocalCopy(context.Background(), Deps{}, artifactNamed(t, "fifo.dump"), p, state.FileIdentity{}, state.LocalContentCheck{}, false, "", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a fifo hashed without error")
		}
	case <-time.After(2 * time.Second):
		// The goroutine stays blocked; the test binary exits regardless.
		t.Error("hashLocalCopy is still blocked on a fifo after 2s")
	}
}
