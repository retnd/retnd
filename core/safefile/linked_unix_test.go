//go:build unix

package safefile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWriteAtomicHonoursTheUmaskLikeAPlainWrite(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	target := filepath.Join(t.TempDir(), "m.json")
	if err := WriteAtomic(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(target)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("under umask 077 the file is %v, want 0600 as os.WriteFile gives", info.Mode().Perm())
	}
}

func TestWriteOwnLinkedWritesAtTheTargetAndKeepsTheLink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "known_hosts")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "known_hosts")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
	if got, _ := os.ReadFile(real); string(got) != "new\n" {
		t.Fatalf("the target reads %q", got)
	}
}

func TestWriteOwnLinkedWithoutALinkCreatesAndReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_hosts")
	for _, content := range []string{"one\n", "two\n"} {
		if err := WriteOwnLinked(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Fatalf("reads %q, want %q", got, content)
		}
	}
}

func TestWriteOwnLinkedKeepsWorkingInAFolderTheUserCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(locked, "known_hosts")
	if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	link := filepath.Join(dir, "known_hosts")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(link, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(real); string(got) != "new\n" {
		t.Fatalf("the target reads %q", got)
	}
}

func TestWriteOwnLinkedCreatesAFileBehindAFolderLink(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkedDir := filepath.Join(dir, "linked")
	if err := os.Symlink(realDir, linkedDir); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwnLinked(filepath.Join(linkedDir, "known_hosts"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(realDir, "known_hosts")); string(got) != "new\n" {
		t.Fatalf("the file reads %q", got)
	}
}

func TestWriteOwnLinkedHelper(t *testing.T) {
	mode := os.Getenv("SAFEFILE_HELPER")
	if mode == "" {
		t.Skip("only runs as a child of the tests that start it")
	}
	path := os.Getenv("SAFEFILE_PATH")
	switch mode {
	case "write":
		err := WriteOwnLinked(path, []byte("new\n"), 0o600)
		fmt.Println("RESULT=" + outcomeOf(err))
	case "main":
		fmt.Println("RESULT=" + mainOutcome(writeAsMain(path)))
	case "swap":
		swapLoop(path, os.Getenv("SAFEFILE_SPARE"))
	}
}

func outcomeOf(err error) string {
	switch {
	case err == nil:
		return "writes"
	case errors.Is(err, ErrSymlink):
		return "refused"
	}
	return "fails"
}

func helperBinary(t *testing.T) (root, binary string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root to set up folders owned by other users")
	}
	root, err := os.MkdirTemp("", "safefile-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(root, "child.test")
	src, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(binary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	return root, binary
}

func childCommand(binary string, uid int, env ...string) *exec.Cmd {
	cmd := exec.Command(binary, "-test.run=^TestWriteOwnLinkedHelper$")
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}}
	return cmd
}

func writeAs(t *testing.T, binary string, uid int, path string) string {
	return childResult(t, binary, uid, "write", path)
}

func childResult(t *testing.T, binary string, uid int, mode, path string) string {
	t.Helper()
	out, err := childCommand(binary, uid, "SAFEFILE_HELPER="+mode, "SAFEFILE_PATH="+path).CombinedOutput()
	if err != nil {
		t.Fatalf("child as %d: %v\n%s", uid, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if result, ok := strings.CutPrefix(line, "RESULT="); ok {
			return result
		}
	}
	t.Fatalf("child as %d printed no result:\n%s", uid, out)
	return ""
}

func chownMode(t *testing.T, path string, uid int, mode os.FileMode) {
	t.Helper()
	if err := os.Lchown(path, uid, uid); err != nil {
		t.Fatal(err)
	}
	if mode != 0 {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func linkAs(t *testing.T, target, link string, uid int) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	chownMode(t, link, uid, 0)
}

type linkCase struct {
	runner, link, where, folders string
}

func (c linkCase) wantNow() string {
	if c.link == "none" {
		return "writes"
	}
	if c.runner == "user" {
		if c.link == "dangling" && c.where == "folder" {
			return "fails"
		}
		if c.folders == "sticky" && c.where == "file" && (c.link == "other" || c.link == "chainother") {
			return "refused"
		}
		return "writes"
	}
	if c.link == "dangling" && c.where == "folder" && c.folders == "closed" {
		return "fails"
	}
	if c.folders == "closed" && c.link != "other" && c.link != "chainother" {
		return "writes"
	}
	return "refused"
}

func linkCases() []linkCase {
	var cases []linkCase
	for _, runner := range []string{"root", "user"} {
		for _, folders := range []string{"closed", "open", "sticky"} {
			cases = append(cases, linkCase{runner, "none", "-", folders})
			links := []string{"own", "other", "chain", "chainother", "dangling"}
			if runner == "user" {
				links = append(links, "root")
			}
			for _, link := range links {
				for _, where := range []string{"file", "folder"} {
					cases = append(cases, linkCase{runner, link, where, folders})
				}
			}
		}
	}
	return cases
}

func buildCase(t *testing.T, root string, c linkCase) (path, checked string) {
	t.Helper()
	const user, stranger = 1000, 1001
	runnerUID, folderUID := 0, 0
	if c.runner == "user" {
		runnerUID = user
	}
	mode := os.FileMode(0o755)
	switch c.folders {
	case "open":
		mode = 0o777
	case "sticky":
		mode = os.ModeSticky | 0o777
	}
	if c.folders != "sticky" {
		folderUID = runnerUID
	}
	hold, tgt := filepath.Join(root, "hold"), filepath.Join(root, "tgt")
	for _, d := range []string{root, hold, tgt} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	chownMode(t, hold, folderUID, mode)
	chownMode(t, tgt, folderUID, mode)
	linkOwner := map[string]int{"own": runnerUID, "other": stranger, "root": 0, "chain": runnerUID, "chainother": stranger, "dangling": runnerUID}[c.link]
	real := filepath.Join(tgt, "real")
	if c.where == "folder" {
		real = filepath.Join(tgt, "known_hosts")
	}
	if c.link != "dangling" {
		if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		chownMode(t, real, runnerUID, 0)
	}
	path, checked = filepath.Join(hold, "known_hosts"), real
	if c.link == "none" {
		if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		chownMode(t, path, runnerUID, 0)
		return path, path
	}
	dest := real
	if c.where == "folder" {
		dest = tgt
	}
	if c.link == "dangling" {
		dest = filepath.Join(tgt, "nowhere")
		checked = dest
		if c.where == "folder" {
			dest = filepath.Join(root, "nodir")
		}
	}
	if c.link == "chain" || c.link == "chainother" {
		linkAs(t, dest, filepath.Join(hold, "second"), linkOwner)
		dest = filepath.Join(hold, "second")
		linkOwner = runnerUID
	}
	if c.where == "folder" {
		linkAs(t, dest, filepath.Join(hold, "linkdir"), linkOwner)
		return filepath.Join(hold, "linkdir", "known_hosts"), checked
	}
	linkAs(t, dest, path, linkOwner)
	return path, checked
}

func mainOutcome(err error) string {
	switch {
	case err == nil:
		return "writes"
	case errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return "refused"
	}
	return "fails"
}

func writeAsMain(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString("new\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func TestWriteOwnLinkedEveryCombinationAgainstMain(t *testing.T) {
	base, binary := helperBinary(t)
	var rows []string
	for i, c := range linkCases() {
		runnerUID := 0
		if c.runner == "user" {
			runnerUID = 1000
		}
		mainPath, _ := buildCase(t, filepath.Join(base, fmt.Sprintf("main%d", i)), c)
		var onMain string
		if c.runner == "root" {
			onMain = mainOutcome(writeAsMain(mainPath))
		} else {
			onMain = childResult(t, binary, runnerUID, "main", mainPath)
		}
		path, checked := buildCase(t, filepath.Join(base, fmt.Sprintf("now%d", i)), c)
		var got string
		if c.runner == "root" {
			got = outcomeOf(WriteOwnLinked(path, []byte("new\n"), 0o600))
		} else {
			got = childResult(t, binary, runnerUID, "write", path)
		}
		content, readErr := os.ReadFile(checked)
		if got == "writes" && (readErr != nil || string(content) != "new\n") {
			t.Errorf("%+v: said it wrote, the target reads %q (%v)", c, content, readErr)
		}
		if got != "writes" && readErr == nil && string(content) != "old\n" {
			t.Errorf("%+v: %s, but the target reads %q", c, got, content)
		}
		if got != c.wantNow() {
			t.Errorf("%+v: %s, want %s", c, got, c.wantNow())
		}
		note := ""
		if got != onMain {
			note = " (differs)"
		}
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %s | %s | %s%s |", c.runner, c.link, c.where, c.folders, onMain, got, note))
	}
	t.Log("\n| runner | link | link is the | folders | main | now |\n| --- | --- | --- | --- | --- | --- |\n" + strings.Join(rows, "\n"))
}

func TestWriteOwnLinkedReachesAFolderTheUserCannotReadThrough711(t *testing.T) {
	base, binary := helperBinary(t)
	outer := filepath.Join(base, "outer")
	inner := filepath.Join(outer, "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	chownMode(t, outer, 0, 0o711)
	chownMode(t, inner, 1000, 0o700)
	if got := writeAs(t, binary, 1000, filepath.Join(inner, "known_hosts")); got != "writes" {
		t.Fatalf("a set under a 711 folder = %s, want writes", got)
	}
	real := filepath.Join(inner, "real")
	if err := os.WriteFile(real, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	chownMode(t, real, 1000, 0)
	linkAs(t, real, filepath.Join(inner, "linked"), 1000)
	if got := writeAs(t, binary, 1000, filepath.Join(inner, "linked")); got != "writes" {
		t.Fatalf("a link under a 711 folder = %s, want writes", got)
	}
}

func TestWriteOwnLinkedHoldsWhenAnotherUserSwapsTheLink1517(t *testing.T) {
	base, binary := helperBinary(t)
	hold := filepath.Join(base, "hold")
	if err := os.Mkdir(hold, 0o755); err != nil {
		t.Fatal(err)
	}
	chownMode(t, hold, 1000, 0o755)
	victim := filepath.Join(base, "rootonly")
	if err := os.WriteFile(victim, []byte("root only\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(hold, "decoy")
	if err := os.WriteFile(decoy, []byte("decoy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	chownMode(t, decoy, 1000, 0)
	link := filepath.Join(hold, "known_hosts")
	linkAs(t, decoy, link, 0)
	spare := filepath.Join(hold, "own-link")
	linkAs(t, victim, spare, 1000)
	swapper := childCommand(binary, 1000, "SAFEFILE_HELPER=swap", "SAFEFILE_PATH="+link, "SAFEFILE_SPARE="+spare)
	if err := swapper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = swapper.Process.Kill()
		_ = swapper.Wait()
	})
	const rounds = 20000
	deadline := time.Now().Add(150 * time.Second)
	counts := map[string]int{}
	done := 0
	for ; done < rounds && time.Now().Before(deadline); done++ {
		counts[outcomeOf(WriteOwnLinked(link, []byte("pwned\n"), 0o600))]++
	}
	if got, _ := os.ReadFile(victim); string(got) != "root only\n" {
		t.Fatalf("after %d rounds the root-only file reads %q (%v)", done, got, counts)
	}
	if done < rounds {
		t.Fatalf("only %d of %d rounds ran in time (%v)", done, rounds, counts)
	}
	t.Logf("%d rounds, outcomes %v", done, counts)
}
