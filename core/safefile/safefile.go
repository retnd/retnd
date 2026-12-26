package safefile

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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
	if os.Geteuid() != 0 {
		return os.OpenFile(path, flag, perm)
	}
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
	if os.Geteuid() != 0 {
		return os.WriteFile(path, data, perm)
	}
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
		name := filepath.Join(dir, tempName(base, n.Int64()))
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

const tempMarker = "retnd-"

func tempName(base string, n int64) string {
	return fmt.Sprintf(".%s%s%d.tmp", tempMarker, nameHash(base), n)
}

func nameHash(base string) string {
	sum := sha256.Sum256([]byte(base))
	return hex.EncodeToString(sum[:8]) + "-"
}

func isOurTempName(name, base string) bool {
	if name == base+".tmp" {
		return true
	}
	rest, ok := strings.CutPrefix(name, "."+tempMarker+nameHash(base))
	if !ok {
		return false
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

func WriteOwnLinked(path string, data []byte, perm os.FileMode) error {
	if os.Geteuid() != 0 {
		return writeInPlace(path, data, perm)
	}
	return writeOwnLinkedAsRoot(path, data, perm)
}

func writeInPlace(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}
