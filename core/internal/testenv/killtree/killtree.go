package killtree

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

type Tree struct {
	Files      int
	FileBytes  int
	Generation int
}

const filesPerDirectory = 100

func (t Tree) OwnBytes() int64 { return int64(t.Files/2) * int64(t.FileBytes) }

func (t Tree) Write(dir string) error {
	for i := range t.Files {
		path := filepath.Join(dir, relativePath(i))

		if i%filesPerDirectory == 0 {
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				return fmt.Errorf("creating the directory of %s: %w", path, err)
			}
		}

		if err := os.WriteFile(path, t.payload(i), 0o600); err != nil {
			return fmt.Errorf("writing %s: %w", path, err)
		}
	}

	return nil
}

func (t Tree) Compare(dir string) error {
	for i := range t.Files {
		got, err := os.ReadFile(filepath.Join(dir, relativePath(i)))
		if err != nil {
			return fmt.Errorf("generation %d: %w", t.Generation, err)
		}

		if !bytes.Equal(got, t.payload(i)) {
			return fmt.Errorf("generation %d: %s does not hold the bytes that were backed up", t.Generation, relativePath(i))
		}
	}

	found := 0

	err := filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			found++
		}

		return err
	})
	if err != nil {
		return fmt.Errorf("walking %s: %w", dir, err)
	}

	if found != t.Files {
		return fmt.Errorf("generation %d: %d files are there and %d were backed up", t.Generation, found, t.Files)
	}

	return nil
}

func (t Tree) payload(i int) []byte {
	var seed [32]byte

	binary.LittleEndian.PutUint64(seed[:8], uint64(i))

	if i%2 == 1 {
		binary.LittleEndian.PutUint64(seed[8:16], uint64(t.Generation))
	}

	payload := make([]byte, t.FileBytes)
	_, _ = rand.NewChaCha8(seed).Read(payload)

	return payload
}

func relativePath(i int) string {
	return filepath.Join(fmt.Sprintf("d%05d", i/filesPerDirectory), fmt.Sprintf("f%02d.bin", i%filesPerDirectory))
}

func ChildTest(name string, env ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.timeout=2h")
	cmd.Env = append(os.Environ(), env...)

	return cmd
}

func DiedOfSIGKILL(waitErr error) bool {
	var exit *exec.ExitError
	if !errors.As(waitErr, &exit) {
		return false
	}

	status, ok := exit.Sys().(syscall.WaitStatus)

	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}
