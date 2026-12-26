package rclone_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/retnd/retnd/core/internal/transport"
	"github.com/retnd/retnd/core/internal/transport/rclone"
)

func TestALocalDirectoryMediumClosesTheCheckAndTheWriteWithALink_1707(t *testing.T) {
	ctx := context.Background()
	adapter := rclone.New()
	root := t.TempDir()
	medium := transport.Medium{ID: "usb", Type: transport.MediumTypeLocalDir, Bucket: root}
	src := filepath.Join(t.TempDir(), "artifact.bin")
	if err := os.WriteFile(src, []byte("the artifact"), 0o600); err != nil {
		t.Fatal(err)
	}
	const key = "retnd/production/pg/a.dump"

	if _, err := adapter.UploadFromLocal(ctx, medium, src, key, transport.UploadOptions{OnlyIfAbsent: true}); err != nil {
		t.Fatalf("the first upload to a free key: %v", err)
	}
	other := filepath.Join(t.TempDir(), "other.bin")
	if err := os.WriteFile(other, []byte("another installation's bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := adapter.UploadFromLocal(ctx, medium, other, key, transport.UploadOptions{OnlyIfAbsent: true})
	if category, ok := transport.CategoryOf(err); !ok || category != transport.Conflict {
		t.Fatalf("the second upload to a taken key answered %v, want a Conflict", err)
	}

	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(key)))
	if err != nil || string(got) != "the artifact" {
		t.Fatalf("the object at the key is %q (%v), want it untouched", got, err)
	}
	entries, err := os.ReadDir(filepath.Dir(filepath.Join(root, filepath.FromSlash(key))))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the directory holds %d entries after a refused upload, want only the object: %v", len(entries), entries)
	}
}

func TestALocalDirectoryObjectCarriesItsClaimInASideFileThatDiesWithTheObject_1707(t *testing.T) {
	ctx := context.Background()
	adapter := rclone.New()
	root := t.TempDir()
	medium := transport.Medium{ID: "usb", Type: transport.MediumTypeLocalDir, Bucket: root}
	src := filepath.Join(t.TempDir(), "artifact.bin")
	if err := os.WriteFile(src, []byte("the artifact"), 0o600); err != nil {
		t.Fatal(err)
	}
	const key = "retnd/production/pg/a.dump"

	if _, err := adapter.UploadFromLocal(ctx, medium, src, key, transport.UploadOptions{OnlyIfAbsent: true, ClaimID: "abcdef0123456789abcdef0123456789"}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	info, err := adapter.StatObject(ctx, medium, key)
	if err != nil || info.ClaimID != "abcdef0123456789abcdef0123456789" {
		t.Fatalf("StatObject = %+v, %v, want the claim id back", info, err)
	}
	listed, err := adapter.ListObjects(ctx, medium, "")
	if err != nil || len(listed) != 1 || listed[0].Key != key {
		t.Fatalf("the listing shows %+v, %v: the side file must not read as an object", listed, err)
	}

	if _, err := adapter.UploadFromLocal(ctx, medium, src, key, transport.UploadOptions{ClaimID: "abcdef0123456789abcdef0123456789"}); err != nil {
		t.Fatalf("a resumed upload over our own object: %v", err)
	}
	if info, _ := adapter.StatObject(ctx, medium, key); info.ClaimID != "abcdef0123456789abcdef0123456789" {
		t.Errorf("after the resume the claim id reads %q", info.ClaimID)
	}

	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(key)), []byte("a stranger's, written over it"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, _ := adapter.StatObject(ctx, medium, key); info.ClaimID != "" {
		t.Errorf("an object somebody replaced still claims to be ours: %q", info.ClaimID)
	}

	if err := adapter.DeleteObject(ctx, medium, key); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "retnd", "production", "pg"))
	if len(entries) != 0 {
		t.Errorf("a deleted object left %d entries behind: %v", len(entries), entries)
	}
}
