package rclone

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/transport"
)

var errCrash = errors.New("the process died here")

const testClaim = "0123456789abcdef0123456789abcdef"

type folder struct {
	t      *testing.T
	a      *Adapter
	medium transport.Medium
	src    string
}

func hardLinksFail() error {
	return &os.LinkError{Op: "link", Err: syscall.EPERM}
}

func newFolder(t *testing.T, hardLinks bool, content []byte) *folder {
	t.Helper()
	prevLink, prevStep := hardLink, localPlaceStep
	t.Cleanup(func() { hardLink, localPlaceStep = prevLink, prevStep })
	if !hardLinks {
		hardLink = func(string, string) error { return hardLinksFail() }
	}
	f := &folder{t: t, a: New(), medium: transport.Medium{ID: "usb", Type: transport.MediumTypeLocalDir, Bucket: t.TempDir()}}
	f.src = filepath.Join(t.TempDir(), "artifact.bin")
	f.write(content)
	return f
}

func (f *folder) write(content []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.src, content, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *folder) crashAt(step string) {
	localPlaceStep = func(s string) error {
		if s == step {
			return errCrash
		}
		return nil
	}
}

func (f *folder) upload(key string, exclusive bool) error {
	f.t.Helper()
	localPlaceStep = func(string) error { return nil }
	return f.uploadKeepingHook(key, exclusive)
}

func (f *folder) uploadKeepingHook(key string, exclusive bool) error {
	_, err := f.a.UploadFromLocal(context.Background(), f.medium, f.src, key, transport.UploadOptions{OnlyIfAbsent: exclusive, ClaimID: testClaim})
	return err
}

func (f *folder) files() []string {
	f.t.Helper()
	var out []string
	_ = filepath.WalkDir(f.medium.Bucket, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(f.medium.Bucket, p)
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func (f *folder) onDisk(key string) ([]byte, bool) {
	b, err := os.ReadFile(filepath.Join(f.medium.Bucket, filepath.FromSlash(key)))
	return b, err == nil
}

func (f *folder) claimOf(key string) string {
	info, err := f.a.StatObject(context.Background(), f.medium, key)
	if err != nil {
		return ""
	}
	return info.ClaimID
}

func (f *folder) onlyTheObjectAndItsSideFile(key string) {
	f.t.Helper()
	want := []string{filepath.FromSlash(key), filepath.FromSlash(key) + localClaimSuffix + "." + claimTag(testClaim)}
	sort.Strings(want)
	got := f.files()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		f.t.Fatalf("the folder holds %v, want exactly %v", got, want)
	}
}

func bothFolderKinds(t *testing.T, run func(t *testing.T, hardLinks bool)) {
	t.Run("hard links", func(t *testing.T) { run(t, true) })
	t.Run("no hard links", func(t *testing.T) { run(t, false) })
}

func TestEveryCrashPointOfAFirstUploadLeavesSomethingTheRetryRecognises_1707(t *testing.T) {
	content := bytes.Repeat([]byte("the artifact "), 4000)
	const key = "retnd/production/pg/a.dump"

	type outcome struct {
		step            string
		hardLinksOnly   bool
		noLinksOnly     bool
		objectAtKey     string
		ownedAfterwards bool
	}
	for _, c := range []outcome{
		{step: "partial-written", objectAtKey: "none"},
		{step: "side-written", objectAtKey: "none"},
		{step: "linked", hardLinksOnly: true, objectAtKey: "whole", ownedAfterwards: true},
		{step: "reserved", noLinksOnly: true, objectAtKey: "empty", ownedAfterwards: true},
	} {
		bothFolderKinds(t, func(t *testing.T, hardLinks bool) {
			if c.hardLinksOnly && !hardLinks || c.noLinksOnly && hardLinks {
				t.Skip("this crash point does not exist in this kind of folder")
			}
			t.Run(c.step, func(t *testing.T) {
				f := newFolder(t, hardLinks, content)
				f.crashAt(c.step)
				if err := f.uploadKeepingHook(key, true); !errors.Is(err, errCrash) {
					t.Fatalf("the upload answered %v, want the crash", err)
				}

				got, present := f.onDisk(key)
				switch c.objectAtKey {
				case "none":
					if present {
						t.Fatalf("a crash at %s left an object at the key", c.step)
					}
				case "whole":
					if !bytes.Equal(got, content) {
						t.Fatalf("the object after the crash is %d bytes, want the artifact", len(got))
					}
				case "empty":
					if !present || len(got) != 0 {
						t.Fatalf("the reserved name should be an empty file, got present=%v len=%d", present, len(got))
					}
				}
				if owned := f.claimOf(key) == testClaim; owned != c.ownedAfterwards {
					t.Fatalf("after a crash at %s the claim id reads as ours = %v, want %v: a reserved name must never read as a stranger's", c.step, owned, c.ownedAfterwards)
				}
				listed, err := f.a.ListObjects(context.Background(), f.medium, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range listed {
					if o.Key != key {
						t.Errorf("the listing shows our own leftover %q", o.Key)
					}
				}

				if c.ownedAfterwards {
					if err := f.upload(key, false); err != nil {
						t.Fatalf("the resume of our own object: %v", err)
					}
				} else if err := f.upload(key, true); err != nil {
					t.Fatalf("the retry over a free key: %v", err)
				}
				if got, _ := f.onDisk(key); !bytes.Equal(got, content) {
					t.Fatalf("after the retry the object is %d bytes, want the artifact", len(got))
				}
				if f.claimOf(key) != testClaim {
					t.Errorf("after the retry the object does not carry the claim")
				}
				f.onlyTheObjectAndItsSideFile(key)
			})
		})
	}
}

func TestAReUploadKilledBetweenTheSideFileAndTheRenameIsStillOurs_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	first := bytes.Repeat([]byte("first ciphertext "), 3000)
	second := bytes.Repeat([]byte("another ciphertext of other length "), 2500)
	bothFolderKinds(t, func(t *testing.T, hardLinks bool) {
		f := newFolder(t, hardLinks, first)
		if err := f.upload(key, true); err != nil {
			t.Fatal(err)
		}
		f.write(second)
		f.crashAt("side-written")
		if err := f.uploadKeepingHook(key, false); !errors.Is(err, errCrash) {
			t.Fatalf("got %v, want the crash", err)
		}
		if got, _ := f.onDisk(key); !bytes.Equal(got, first) {
			t.Fatal("the old object changed before the rename")
		}
		if f.claimOf(key) != testClaim {
			t.Fatal("the old object, still ours, reads as a stranger's after the re-upload was killed: the resume would be refused")
		}
		if err := f.upload(key, false); err != nil {
			t.Fatal(err)
		}
		if got, _ := f.onDisk(key); !bytes.Equal(got, second) {
			t.Fatal("the resume did not write the new content")
		}
		if f.claimOf(key) != testClaim {
			t.Fatal("the new object does not carry the claim")
		}
		f.onlyTheObjectAndItsSideFile(key)
	})
}

func TestAFolderWithoutHardLinksStillRefusesATakenKey_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	f := newFolder(t, false, []byte("the artifact"))
	stranger := filepath.Join(f.medium.Bucket, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(stranger), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stranger, []byte("somebody's older backup"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := f.upload(key, true)

	if category, ok := transport.CategoryOf(err); !ok || category != transport.Conflict {
		t.Fatalf("answered %v, want a Conflict", err)
	}
	if got, _ := f.onDisk(key); string(got) != "somebody's older backup" {
		t.Fatalf("the stranger's file now holds %q", got)
	}
	for _, name := range f.files() {
		if strings.HasSuffix(name, ".partial") {
			t.Errorf("a refused upload left %q behind", name)
		}
	}
}

func TestOurLeftoverPartialsGoAtTheNextUploadAndInScrubAndOthersAreListedAsUnknown_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	content := bytes.Repeat([]byte("x"), 50000)
	f := newFolder(t, true, content)
	f.crashAt("partial-written")
	if err := f.uploadKeepingHook(key, true); !errors.Is(err, errCrash) {
		t.Fatal(err)
	}
	var partials []string
	for _, n := range f.files() {
		if strings.HasSuffix(n, ".partial") {
			partials = append(partials, n)
		}
	}
	if len(partials) != 1 {
		t.Fatalf("the crash left %v, want one partial as big as the backup", partials)
	}
	if !strings.Contains(partials[0], ".retnd-"+claimTag(testClaim)+"-") {
		t.Fatalf("the partial %q does not carry the claim id in its name", partials[0])
	}

	if err := f.upload(key, true); err != nil {
		t.Fatal(err)
	}
	f.onlyTheObjectAndItsSideFile(key)

	f.crashAt("partial-written")
	_ = f.uploadKeepingHook("retnd/production/pg/b.dump", true)
	foreign := filepath.Join(f.medium.Bucket, "retnd/production/pg/c.dump.retnd-deadbeef.partial")
	if err := os.WriteFile(foreign, []byte("not ours"), 0o600); err != nil {
		t.Fatal(err)
	}
	live := func(string) bool { return true }
	if n, err := f.a.SweepLeftovers(context.Background(), f.medium, "retnd/production/pg", live); err != nil || n != 0 {
		t.Fatalf("a sweep with the move still live removed %d (%v), want 0", n, err)
	}
	dead := func(string) bool { return false }
	if n, err := f.a.SweepLeftovers(context.Background(), f.medium, "retnd/production/pg", dead); err != nil || n != 0 {
		t.Fatalf("a sweep within the first day removed %d (%v), want 0", n, err)
	}
	afterADay(t)
	if n, err := f.a.SweepLeftovers(context.Background(), f.medium, "retnd/production/pg", dead); err != nil || n != 1 {
		t.Fatalf("a sweep with no live move removed %d (%v), want the one partial", n, err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("a file that is not ours was removed: %v", err)
	}
	listed, err := f.a.ListObjects(context.Background(), f.medium, "")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, o := range listed {
		keys = append(keys, o.Key)
	}
	if !strings.Contains(strings.Join(keys, " "), "c.dump.retnd-deadbeef.partial") {
		t.Fatalf("the listing %v hides a file that is not ours", keys)
	}
}

func TestLongNamesStillGetTheirSideFileAndTemporaryName_1707(t *testing.T) {
	content := []byte("the artifact")
	for _, n := range []int{150, 219, 240, 255} {
		bothFolderKinds(t, func(t *testing.T, hardLinks bool) {
			name := strings.Repeat("n", n-len(".dump")) + ".dump"
			key := "retnd/production/pg/" + name
			f := newFolder(t, hardLinks, content)

			if err := f.upload(key, true); err != nil {
				t.Fatalf("a %d byte name: %v", n, err)
			}
			if f.claimOf(key) != testClaim {
				t.Fatalf("a %d byte name lost its claim", n)
			}
			if err := f.upload(key, false); err != nil {
				t.Fatalf("a %d byte name, resumed: %v", n, err)
			}
			if err := f.a.DeleteObject(context.Background(), f.medium, key); err != nil {
				t.Fatal(err)
			}
			if left := f.files(); len(left) != 0 {
				t.Fatalf("deleting a %d byte name left %v", n, left)
			}
		})
	}
}

func afterADay(t *testing.T) {
	t.Helper()
	prev := sweepNow
	t.Cleanup(func() { sweepNow = prev })
	sweepNow = func() time.Time { return time.Now().Add(25 * time.Hour) }
}

func (f *folder) plant(name string, content string) string {
	f.t.Helper()
	path := filepath.Join(f.medium.Bucket, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func TestASweepLeavesAFreshPartialOfAnotherInstallationAndOurOwnMoveStartedInBetween_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	f := newFolder(t, true, bytes.Repeat([]byte("x"), 20000))
	foreign := f.plant("retnd/production/pg/c.dump.retnd-0f0f0f0f0f0f-0123456789abcdef.partial", "another installation, mid-upload")
	f.crashAt("partial-written")
	if err := f.uploadKeepingHook(key, true); !errors.Is(err, errCrash) {
		t.Fatal(err)
	}
	dead := func(string) bool { return false }

	n, err := f.a.SweepLeftovers(context.Background(), f.medium, "retnd/production/pg", dead)

	if err != nil || n != 0 {
		t.Fatalf("a sweep over fresh partials removed %d (%v), want 0", n, err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("a fresh partial of another installation was deleted: %v", err)
	}
	if left := len(f.files()); left != 2 {
		t.Fatalf("the folder holds %v, want both partials and no more", f.files())
	}

	afterADay(t)
	if n, err := f.a.SweepLeftovers(context.Background(), f.medium, "retnd/production/pg", dead); err != nil || n != 2 {
		t.Fatalf("a sweep a day later removed %d (%v), want both", n, err)
	}
}

func TestATakenKeyIsRefusedBeforeAnySideFileOrTemporaryFileIsWritten_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	bothFolderKinds(t, func(t *testing.T, hardLinks bool) {
		f := newFolder(t, hardLinks, []byte("the artifact"))
		f.plant(key, "somebody's older backup")

		err := f.upload(key, true)

		if category, ok := transport.CategoryOf(err); !ok || category != transport.Conflict {
			t.Fatalf("answered %v, want a Conflict", err)
		}
		if got := f.files(); len(got) != 1 {
			t.Fatalf("a refused upload left %v next to the stranger's file", got)
		}
	})
}

func TestTwoInstallationsNeverShareASideFile_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	const other = "fedcba9876543210fedcba9876543210"
	bothFolderKinds(t, func(t *testing.T, hardLinks bool) {
		f := newFolder(t, hardLinks, []byte("the artifact"))
		if err := f.upload(key, true); err != nil {
			t.Fatal(err)
		}

		_, err := f.a.UploadFromLocal(context.Background(), f.medium, f.src, key, transport.UploadOptions{OnlyIfAbsent: true, ClaimID: other})

		if category, ok := transport.CategoryOf(err); !ok || category != transport.Conflict {
			t.Fatalf("answered %v, want a Conflict", err)
		}
		if f.claimOf(key) != testClaim {
			t.Fatal("the second installation's attempt changed whose object this is")
		}
		f.onlyTheObjectAndItsSideFile(key)
	})
}

func TestACrashWhileWritingTheSideFileLeavesNothingBehindAtTheNextUpload_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	f := newFolder(t, true, []byte("the artifact"))
	ours := f.plant(key+".retnd-claim."+claimTag(testClaim)+".0123456789abcdef.partial", "half a line")
	theirs := f.plant(key+".retnd-claim.0f0f0f0f0f0f.0123456789abcdef.partial", "another installation")

	if err := f.upload(key, true); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(ours); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("our side file's partial is still there: %v", err)
	}
	if _, err := os.Stat(theirs); err != nil {
		t.Fatalf("another installation's side file partial was removed: %v", err)
	}
	listed, err := f.a.ListObjects(context.Background(), f.medium, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 {
		t.Fatalf("the listing shows %d objects, want only the artifact: %+v", len(listed), listed)
	}
}

func TestAnEmptyFileNextToATwoLineSideFileIsOursAndWithoutOurSideFileIsAStrangers_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	f := newFolder(t, false, []byte("the artifact"))
	f.plant(key, "")
	if f.claimOf(key) != "" {
		t.Fatal("an empty file with no side file of ours reads as ours")
	}
	side := filepath.Join(f.medium.Bucket, filepath.FromSlash(key)+localClaimSuffix+"."+claimTag(testClaim))
	two := testClaim + " 7 11\n" + testClaim + " 9 13\n"
	if err := os.WriteFile(side, []byte(two), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := f.claimOf(key); got != testClaim {
		t.Fatalf("an empty file next to our two-line side file reads %q, want ours", got)
	}
	if err := f.upload(key, false); err != nil {
		t.Fatalf("the resume over our own reservation: %v", err)
	}
	if got, _ := f.onDisk(key); string(got) != "the artifact" {
		t.Fatalf("the object holds %q", got)
	}
}

func TestAFailedRenameLeavesNoReservationBehind_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	f := newFolder(t, false, []byte("the artifact"))
	localPlaceStep = func(step string) error {
		if step == "reserved" {
			for _, name := range f.files() {
				if strings.HasSuffix(name, ".partial") {
					_ = os.Remove(filepath.Join(f.medium.Bucket, name))
				}
			}
		}
		return nil
	}

	err := f.uploadKeepingHook(key, true)

	if err == nil {
		t.Fatal("an upload whose rename failed answered success")
	}
	if _, present := f.onDisk(key); present {
		t.Fatal("the failed rename left the empty reservation at the key, which now reads as an object")
	}
	if err := f.upload(key, true); err != nil {
		t.Fatalf("the retry after the failed rename: %v", err)
	}
}

func TestAnAgedPartialOfALiveMoveStaysInTheSweep_1707(t *testing.T) {
	const key = "retnd/production/pg/a.dump"
	f := newFolder(t, true, bytes.Repeat([]byte("x"), 20000))
	f.crashAt("partial-written")
	if err := f.uploadKeepingHook(key, true); !errors.Is(err, errCrash) {
		t.Fatal(err)
	}
	afterADay(t)
	live := func(tag string) bool { return tag == claimTag(testClaim) }

	n, err := f.a.SweepLeftovers(context.Background(), f.medium, "retnd/production/pg", live)

	if err != nil || n != 0 {
		t.Fatalf("a sweep removed %d (%v) of a partial whose move is still live, however old it is", n, err)
	}
	if len(f.files()) != 1 {
		t.Fatalf("the folder holds %v, want the live move's partial", f.files())
	}
}
