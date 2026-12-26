package rclone

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	rfs "github.com/rclone/rclone/fs"

	"github.com/retnd/retnd/core/internal/transport"
)

const (
	localClaimSuffix = ".retnd-claim"
	longestPlainName = 100
	claimTagLength   = 12
)

var (
	hardLink       = os.Link
	localPlaceStep = func(string) error { return nil }

	ourSideFile    = regexp.MustCompile(`\.retnd-claim(\.[0-9a-f]{16}\.partial)?$`)
	ourPartialFile = regexp.MustCompile(`\.retnd-(?:[0-9a-f]{12}|none)-[0-9a-f]{16}\.partial(?:\.[^./]+\.partial)?$`)
	ourPartialTag  = regexp.MustCompile(`\.retnd-([0-9a-f]{12}|none)-[0-9a-f]{16}\.partial`)
)

func isOurLocalLeftover(key string) bool {
	name := filepath.Base(key)
	return ourSideFile.MatchString(name) || ourPartialFile.MatchString(name)
}

func claimTag(claim string) string {
	if len(claim) < claimTagLength {
		return "none"
	}
	return claim[:claimTagLength]
}

func localSideBase(medium transport.Medium, key string) string {
	dir, base := filepath.Split(filepath.Join(medium.Bucket, filepath.FromSlash(key)))
	if len(base) > longestPlainName {
		sum := sha256.Sum256([]byte(base))
		base = "retnd-" + hex.EncodeToString(sum[:20])
	}
	return filepath.Join(dir, base)
}

func localSidePath(medium transport.Medium, key string) string {
	return localSideBase(medium, key) + localClaimSuffix
}

type claimLine struct {
	id    string
	size  int64
	mtime int64
}

func readClaimLines(path string) []claimLine {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var lines []claimLine
	for _, l := range strings.Split(string(raw), "\n") {
		f := strings.Fields(l)
		if len(f) != 3 {
			continue
		}
		size, err1 := strconv.ParseInt(f[1], 10, 64)
		mtime, err2 := strconv.ParseInt(f[2], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		lines = append(lines, claimLine{f[0], size, mtime})
	}
	return lines
}

func writeClaimLines(path string, lines []claimLine) error {
	var b strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&b, "%s %d %d\n", l.id, l.size, l.mtime)
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + "." + hex.EncodeToString(suffix) + ".partial"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func localClaimOf(medium transport.Medium, key string) string {
	lines := readClaimLines(localSidePath(medium, key))
	if len(lines) == 0 {
		return ""
	}
	st, err := os.Stat(filepath.Join(medium.Bucket, filepath.FromSlash(key)))
	if err != nil {
		return ""
	}
	for _, l := range lines {
		if st.Size() == l.size && st.ModTime().UnixNano() == l.mtime {
			return l.id
		}
	}
	if st.Size() == 0 {
		return lines[len(lines)-1].id
	}
	return ""
}

func (a *Adapter) placeOnLocalDir(ctx context.Context, medium transport.Medium, dstFs rfs.Fs, key string, srcObj rfs.Object, claim string, exclusive bool) (transport.UploadResult, error) {
	permanent := func(err error) (transport.UploadResult, error) {
		return transport.UploadResult{}, transport.NewError(transport.Permanent, "upload_from_local", err)
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return permanent(err)
	}
	finalPath := filepath.Join(medium.Bucket, filepath.FromSlash(key))
	sideBase := localSideBase(medium, key)
	sidePath := sideBase + localClaimSuffix
	tag := claimTag(claim)
	sweepLeftoversOf(sideBase, tag)

	tempPath := sideBase + ".retnd-" + tag + "-" + hex.EncodeToString(suffix) + ".partial"
	tempKey, err := filepath.Rel(medium.Bucket, tempPath)
	if err != nil {
		return permanent(err)
	}
	tempKey = filepath.ToSlash(tempKey)
	if _, err := a.copyToKey(ctx, dstFs, tempKey, srcObj, false, ""); err != nil {
		_ = os.Remove(tempPath)
		return transport.UploadResult{}, WrapCtx(ctx, "upload_from_local", err)
	}
	if err := localPlaceStep("partial-written"); err != nil {
		return transport.UploadResult{}, err
	}
	abandon := func(err error) (transport.UploadResult, error) {
		_ = os.Remove(tempPath)
		return permanent(err)
	}

	if claim != "" {
		st, err := os.Stat(tempPath)
		if err != nil {
			return abandon(err)
		}
		lines := []claimLine{{claim, st.Size(), st.ModTime().UnixNano()}}
		if !exclusive {
			for _, l := range readClaimLines(sidePath) {
				if l.id == claim {
					lines = append([]claimLine{l}, lines...)
				}
			}
		} else if _, statErr := os.Lstat(finalPath); errors.Is(statErr, fs.ErrNotExist) {
			_ = os.Remove(sidePath)
		}
		if err := writeClaimLines(sidePath, lines); err != nil {
			return abandon(err)
		}
		if err := localPlaceStep("side-written"); err != nil {
			return transport.UploadResult{}, err
		}
	}

	if exclusive {
		if err := hardLink(tempPath, finalPath); err == nil {
			_ = os.Remove(tempPath)
			if err := localPlaceStep("linked"); err != nil {
				return transport.UploadResult{}, err
			}
			tidySideFile(sidePath, claim, finalPath)
			return transport.UploadResult{Key: key, BytesUploaded: srcObj.Size()}, nil
		} else if errors.Is(err, os.ErrExist) {
			_ = os.Remove(tempPath)
			return transport.UploadResult{}, transport.NewError(transport.Conflict, "upload_from_local",
				fmt.Errorf("%q already holds an object at %q", medium.ID, key))
		}
		reserved, err := os.OpenFile(finalPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			_ = os.Remove(tempPath)
			if errors.Is(err, os.ErrExist) {
				return transport.UploadResult{}, transport.NewError(transport.Conflict, "upload_from_local",
					fmt.Errorf("%q already holds an object at %q", medium.ID, key))
			}
			return permanent(err)
		}
		_ = reserved.Close()
		if err := localPlaceStep("reserved"); err != nil {
			return transport.UploadResult{}, err
		}
		if err := os.Rename(tempPath, finalPath); err != nil {
			_ = os.Remove(finalPath)
			return abandon(err)
		}
		tidySideFile(sidePath, claim, finalPath)
		return transport.UploadResult{Key: key, BytesUploaded: srcObj.Size()}, nil
	}

	if err := os.Rename(tempPath, finalPath); err != nil {
		return abandon(err)
	}
	tidySideFile(sidePath, claim, finalPath)
	return transport.UploadResult{Key: key, BytesUploaded: srcObj.Size()}, nil
}

func tidySideFile(sidePath, claim, finalPath string) {
	if claim == "" {
		return
	}
	st, err := os.Stat(finalPath)
	if err != nil {
		return
	}
	_ = writeClaimLines(sidePath, []claimLine{{claim, st.Size(), st.ModTime().UnixNano()}})
}

func sweepLeftoversOf(sideBase, tag string) {
	matches, _ := filepath.Glob(escapeGlob(sideBase) + ".retnd-" + tag + "-*.partial*")
	for _, p := range matches {
		_ = os.Remove(p)
	}
}

func escapeGlob(p string) string {
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[").Replace(p)
}

func (a *Adapter) SweepLeftovers(ctx context.Context, medium transport.Medium, prefix string, live func(tag string) bool) (int, error) {
	if medium.Type != transport.MediumTypeLocalDir {
		return 0, nil
	}
	root := filepath.Join(medium.Bucket, filepath.FromSlash(prefix))
	removed := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !ourPartialFile.MatchString(d.Name()) {
			return nil
		}
		if sub := ourPartialTag.FindStringSubmatch(d.Name()); len(sub) == 2 && (sub[1] == "none" || !live(sub[1])) {
			if os.Remove(path) == nil {
				removed++
			}
		}
		return nil
	})
	return removed, err
}
