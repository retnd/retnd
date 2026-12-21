package machines

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeyscanWaitsOutAnSSHDThatIsSlowToAnswerOnABusyDaemon(t *testing.T) {
	dir := t.TempDir()
	started := shellQuote(filepath.Join(dir, "started"))
	script := "#!/bin/sh\n" +
		"[ -f " + started + " ] || date +%s > " + started + "\n" +
		"if [ $(( $(date +%s) - $(cat " + started + ") )) -lt 17 ]; then exit 1; fi\n" +
		"printf '[127.0.0.1]:2222 ssh-ed25519 AAAAC3Nz\\n[127.0.0.1]:2222 ssh-rsa AAAAB3Nz\\n'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh-keyscan"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	known := filepath.Join(dir, "known_hosts")
	keyscan(t, "127.0.0.1", 2222, known)
	got, err := os.ReadFile(known)
	if err != nil || !strings.Contains(string(got), "ssh-rsa") || !strings.Contains(string(got), "ssh-ed25519") {
		t.Fatalf("keyscan wrote %q (%v), want both host keys once sshd answered 17 s in", got, err)
	}
}
