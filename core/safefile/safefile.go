package safefile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrSymlink = errors.New("safefile: refusing to follow a symbolic link")

const staleTempAge = 10 * time.Minute

func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, flag|noFollowFlags, perm)
	if err != nil {
		if isLinkRefusal(err) {
			return nil, fmt.Errorf("%w: %s is a symbolic link, and retnd does not write or lock through a link in a folder another user may write to; remove the link, or point retnd at the real file", ErrSymlink, path)
		}
		return nil, err
	}
	return f, nil
}

func WriteNew(path string, data []byte, perm os.FileMode) error {
	f, err := OpenNoFollow(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	removeStaleTemps(dir, base)
	tmp, name, err := createTemp(dir, base, perm)
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	_ = tmp.Sync()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func createTemp(dir, base string, perm os.FileMode) (*os.File, string, error) {
	var lastErr error
	for i := 0; i < 100; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(1_000_000_000))
		if err != nil {
			return nil, "", err
		}
		name := filepath.Join(dir, fmt.Sprintf("%s.%d.tmp", base, n.Int64()))
		f, err := OpenNoFollow(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err == nil {
			return f, name, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
		lastErr = err
	}
	return nil, "", lastErr
}

func removeStaleTemps(dir, base string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !isOurTempName(e.Name(), base) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || !ownedByUs(info) || time.Since(info.ModTime()) <= staleTempAge {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

func isOurTempName(name, base string) bool {
	rest, ok := strings.CutPrefix(name, base+".")
	if !ok {
		return false
	}
	if rest == "tmp" {
		return true
	}
	digits, ok := strings.CutSuffix(rest, ".tmp")
	if !ok || digits == "" {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func ResolveOwnLink(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("%w: %s is a link whose target cannot be resolved (%v); fix or remove the link", ErrSymlink, path, err)
	}
	targetInfo, err := os.Stat(target)
	if err != nil || !targetInfo.Mode().IsRegular() || !ownedByUs(targetInfo) {
		return "", fmt.Errorf("%w: %s is a link to %s, which is not a regular file owned by the user running retnd; make that user own the file, or replace the link with the file", ErrSymlink, path, target)
	}
	return target, nil
}
