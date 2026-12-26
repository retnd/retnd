package rclone

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/transport"
)

func TestOnAFilesystemThatRefusesHardLinksForReal_1707(t *testing.T) {
	root := os.Getenv("RETND_TEST_NOLINK_FOLDER")
	if root == "" {
		t.Skip("set RETND_TEST_NOLINK_FOLDER to a directory on a vfat or exFAT mount")
	}
	probe := filepath.Join(root, "probe")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(probe, probe+".link"); err == nil {
		t.Fatal("this folder allows hard links, so it proves nothing")
	}
	t.Logf("link on this folder answers: %v", os.Link(probe, probe+".link"))
	_ = os.Remove(probe)

	content := bytes.Repeat([]byte("the artifact "), 5000)
	key := "retnd/production/pg/" + strings.Repeat("n", 80) + ".dump"
	longKey := "retnd/production/pg/" + strings.Repeat("m", 250) + ".dump"[:5]
	f := &folder{t: t, a: New(), medium: transport.Medium{ID: "usb", Type: transport.MediumTypeLocalDir, Bucket: root}}
	f.src = filepath.Join(t.TempDir(), "artifact.bin")
	f.write(content)

	for _, k := range []string{key, longKey} {
		if err := f.upload(k, true); err != nil {
			t.Fatalf("first upload of %d byte key: %v", len(k), err)
		}
		if got, _ := f.onDisk(k); !bytes.Equal(got, content) {
			t.Fatal("the object is not the artifact")
		}
		if f.claimOf(k) != testClaim {
			t.Fatal("the object does not carry the claim")
		}
		err := f.upload(k, true)
		if category, ok := transport.CategoryOf(err); !ok || category != transport.Conflict {
			t.Fatalf("a second exclusive upload answered %v, want a Conflict", err)
		}
		if err := f.upload(k, false); err != nil {
			t.Fatalf("resume: %v", err)
		}
		if err := f.a.DeleteObject(context.Background(), f.medium, k); err != nil {
			t.Fatal(err)
		}
	}

	f.crashAt("reserved")
	if err := f.uploadKeepingHook(key, true); !errors.Is(err, errCrash) {
		t.Fatalf("got %v, want the crash", err)
	}
	if got, ok := f.onDisk(key); !ok || len(got) != 0 {
		t.Fatalf("the reserved name should be an empty file")
	}
	if f.claimOf(key) != testClaim {
		t.Fatal("the reserved name does not read as ours")
	}
	if err := f.upload(key, false); err != nil {
		t.Fatalf("resume over the reserved name: %v", err)
	}
	if got, _ := f.onDisk(key); !bytes.Equal(got, content) {
		t.Fatal("the resume did not write the artifact")
	}
	f.onlyTheObjectAndItsSideFile(key)
}
