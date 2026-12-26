package kopia_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kopia/kopia/repo/object"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/backupengine/kopia"
	"github.com/retnd/retnd/core/internal/model"
)

func repeatedDirectories1860(t *testing.T) *verifyFixture {
	t.Helper()

	return newFixtureOfTree(t, func(srcDir string) (int64, int64) {
		t.Helper()

		payloads := map[string][]byte{}
		for _, name := range []string{"a.bin", "b.bin", "c.bin", "d.bin"} {
			payloads[name] = make([]byte, verifyFileSize)
			if _, err := rand.Read(payloads[name]); err != nil {
				t.Fatal(err)
			}
		}

		paths := []string{filepath.Join("other", "deep", "d.bin")}
		for i := range 4 {
			for _, name := range []string{"a.bin", "b.bin", "c.bin"} {
				paths = append(paths, filepath.Join(fmt.Sprintf("copy-%d", i), name))
			}
		}

		for _, p := range paths {
			full := filepath.Join(srcDir, p)
			mustWrite(t, full, payloads[filepath.Base(p)])

			if err := os.Chtimes(full, time.Unix(1700000000, 0), time.Unix(1700000000, 0)); err != nil {
				t.Fatal(err)
			}
		}

		return int64(len(paths)), int64(len(paths)) * verifyFileSize
	})
}

func corruptOneObject1860(t *testing.T, dir string) {
	t.Helper()

	size, path := largestFile(t, dir)

	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.WriteAt(make([]byte, 4096), size*3/8); err != nil {
		t.Fatal(err)
	}

	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTheReportOfATreeWithRepeatedDirectoriesIsPinnedAtEveryLevel_1860(t *testing.T) {
	const (
		structural = model.LevelStructural
		sample     = model.LevelContentSample
		full       = model.LevelContentFull
		drill      = model.LevelRestoreDrill
	)

	type outcome struct {
		level                                               model.VerificationLevel
		objects, files, bytes, blobs, restored, hashes, bad int64
		failed                                              bool
	}

	for _, tc := range []struct {
		name    string
		damage  func(t *testing.T, dir string)
		cancel  bool
		finding string
		want    map[model.VerificationLevel]outcome
	}{
		{
			name: "intact",
			want: map[model.VerificationLevel]outcome{
				structural: {level: structural, objects: 8},
				sample:     {level: sample, objects: 8, files: 2, bytes: 2 * verifyFileSize, blobs: 1},
				full:       {level: full, objects: 8, files: 4, bytes: 4 * verifyFileSize, blobs: 1},
				drill:      {level: drill, objects: 8, files: 13, bytes: 13 * verifyFileSize, blobs: 1, restored: 13, hashes: 13},
			},
		},
		{
			name:    "a missing pack",
			damage:  removeLargestBlob,
			finding: "storage does not hold",
			want: map[model.VerificationLevel]outcome{
				structural: {level: structural, objects: 8},
				sample:     {objects: 8, bad: 4, failed: true},
				full:       {objects: 8, bad: 4, failed: true},
				drill:      {objects: 8, bad: 4, failed: true},
			},
		},
		{
			name:    "one damaged object",
			damage:  corruptOneObject1860,
			finding: "could not be read back",
			want: map[model.VerificationLevel]outcome{
				structural: {level: structural, objects: 8},
				full:       {objects: 8, files: 3, bytes: 3 * verifyFileSize, blobs: 1, bad: 1, failed: true},
				drill:      {objects: 8, blobs: 1, failed: true},
			},
		},
		{
			name:    "cancelled while the root is read",
			cancel:  true,
			finding: "was cancelled",
			want: map[model.VerificationLevel]outcome{
				structural: {objects: 1, bad: 2, failed: true},
				sample:     {objects: 1, bad: 2, failed: true},
				full:       {objects: 1, bad: 2, failed: true},
				drill:      {objects: 1, bad: 2, failed: true},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := repeatedDirectories1860(t)
			rep := f.repo

			if tc.damage != nil {
				rep = f.reopenDamaged(t, func(dir string) { tc.damage(t, dir) })
			}

			cancel := func() {}
			if tc.cancel {
				kopia.FlakyObjects1844(rep, func(id object.ID, _ object.Reader) error {
					if strings.HasPrefix(id.String(), "k") {
						cancel()
					}

					return nil
				})
			}

			for level, want := range tc.want {
				ctx, stop := context.WithCancel(context.Background())
				cancel = stop

				report, err := rep.Verify(ctx, f.snapshot.ID, backupengine.VerifyRequest{
					Level:         level,
					SamplePercent: 50,
					RestoreTarget: filepath.Join(t.TempDir(), "drill"),
				})

				stop()

				got := outcome{
					level: report.Level, objects: report.ObjectsVerified, files: report.FilesVerified, bytes: report.BytesVerified,
					blobs: report.BlobsChecked, restored: report.FilesRestored, hashes: report.HashesMatched, bad: int64(len(report.Errors)),
					failed: err != nil,
				}
				if got != want {
					t.Errorf("%s: got %+v, want %+v (err %v, findings %v)", level, got, want, err, report.Errors)
				}

				if errors.Is(err, context.Canceled) != tc.cancel {
					t.Errorf("%s: error %v, want a cancellation: %v", level, err, tc.cancel)
				}

				for _, finding := range report.Errors {
					if !strings.Contains(finding, tc.finding) {
						t.Errorf("%s: finding %q does not say %q", level, finding, tc.finding)
					}
				}
			}
		})
	}
}
