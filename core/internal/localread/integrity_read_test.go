package localread

import (
	"context"
	"testing"
)

func TestAnIntegrityReadHasNoBucketAndIsCountedPerOpAndPerDrive(t *testing.T) {
	lim := &countingLimiter{}
	fsys := &memFS{files: map[string][]byte{"/a": payload(500), "/b": payload(700)}}
	r := New(Options{Limiter: lim, FS: fsys})
	r.Attribute(func(p string) string {
		if p == "/a" {
			return "sda"
		}
		return "sdb"
	})

	unlimited := r.WithoutLimit()
	for _, p := range []string{"/a", "/b"} {
		if _, _, err := unlimited.SHA256(context.Background(), OpScrub, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := r.SHA256(context.Background(), OpScrub, "/a"); err != nil {
		t.Fatal(err)
	}

	if lim.bytes != 500 {
		t.Errorf("the bucket paced %d bytes, want only the 500 the limited reader read", lim.bytes)
	}
	if got := r.Totals()[OpScrub]; got != 1700 {
		t.Errorf("scrub total = %d, want 1700 from both readers", got)
	}
	read := r.Attributed().Read
	if read["sda"] != 1000 || read["sdb"] != 700 {
		t.Errorf("per drive reads = %v, want sda 1000 and sdb 700", read)
	}
}
