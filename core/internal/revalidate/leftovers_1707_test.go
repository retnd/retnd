package revalidate

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/transport"
)

type folderMediums struct{ id string }

func (m folderMediums) MediumFor(id string) (transport.Medium, bool) {
	if id != m.id {
		return transport.Medium{}, false
	}
	return transport.Medium{ID: id, Type: transport.MediumTypeLocalDir, Bucket: "/folder", Prefix: "retnd"}, true
}

type sweepingStore struct {
	*listingStore
	prefixes []string
	live     func(string) bool
}

func (s *sweepingStore) SweepLeftovers(_ context.Context, _ transport.Medium, prefix string, live func(string) bool) (int, error) {
	s.prefixes = append(s.prefixes, prefix)
	s.live = live
	return 0, nil
}

func TestAScrubOfALocalFolderSweepsOurLeftoversBeforeItListsAndKeepsLiveOnes_1707(t *testing.T) {
	content := []byte("the bytes that moved")
	j, a := onMedium(t, "kept.dump", content)
	known := mediumCopy(t, j, a).Location
	store := &sweepingStore{listingStore: &listingStore{keyedObjectStore: &keyedObjectStore{objects: map[string]int64{known: int64(len(content))}}}}

	if _, err := Run(context.Background(), Deps{Journal: j, Store: store, Mediums: folderMediums{id: "offsite"}}, a.Set, scrubCfg); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(store.prefixes) != 1 || store.prefixes[0] != setNamespace {
		t.Fatalf("the sweep was asked for %v, want the set's namespace %q once", store.prefixes, setNamespace)
	}
	if store.live == nil || store.live("0123456789ab") {
		t.Fatal("with no move holding a claim, no tag may count as live")
	}
	if len(store.listed) == 0 {
		t.Fatal("the listing did not happen")
	}
}

func TestAScrubOfAnS3MediumDoesNotSweep_1707(t *testing.T) {
	content := []byte("the bytes that moved")
	j, a := onMedium(t, "kept.dump", content)
	known := mediumCopy(t, j, a).Location
	store := &sweepingStore{listingStore: &listingStore{keyedObjectStore: &keyedObjectStore{objects: map[string]int64{known: int64(len(content))}}}}

	if _, err := Run(context.Background(), Deps{Journal: j, Store: store, Mediums: prefixedMediums{id: "offsite"}}, a.Set, scrubCfg); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(store.prefixes) != 0 {
		t.Fatalf("an S3 medium was swept: %v", store.prefixes)
	}
}
