package localread

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttributionCountsReadsAndWritesByTheKeyOfThePath(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte(strings.Repeat("x", 1000)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := New(Options{})
	r.Attribute(func(p string) string {
		if p == a {
			return "sda"
		}
		return ""
	})
	for _, p := range []string{a, a, b} {
		if _, _, err := r.SHA256(context.Background(), OpScrub, p); err != nil {
			t.Fatal(err)
		}
	}
	r.Wrote(a, 4000)
	r.Wrote(b, 5)
	r.Wrote(a, -1)
	got := r.Attributed()
	if got.Read["sda"] != 2000 || got.Read[""] != 1000 || got.Written["sda"] != 4000 || got.Written[""] != 5 || got.Since.IsZero() {
		t.Fatalf("%+v", got)
	}
	if r.Totals()[OpScrub] != 3000 {
		t.Fatalf("the per-op totals are unchanged: %v", r.Totals())
	}
}

func TestAttributionOnANilReaderIsNothing(t *testing.T) {
	var r *Reader
	r.Attribute(func(string) string { return "x" })
	r.Wrote("/a", 5)
	if got := r.Attributed(); len(got.Read) != 0 || len(got.Written) != 0 {
		t.Fatalf("%+v", got)
	}
}
