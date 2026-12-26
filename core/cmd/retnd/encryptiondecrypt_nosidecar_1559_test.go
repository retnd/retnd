package main

import (
	"bytes"
	"os"
	"testing"
)

func TestDecryptOpensACopyFromTheBundleAndARecordedDigestWithNoSidecar_1559(t *testing.T) {
	f := newDecryptFixture(t)
	code, stdout, stderr := runAll(t, "encryption", "decrypt", f.object, "--bundle", f.bundle, "--digest", f.plainHash, "--out", f.out)
	if code != exitOK {
		t.Fatalf("decrypt exited %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if got, _ := os.ReadFile(f.out); !bytes.Equal(got, f.plaintext) {
		t.Fatalf("the recovered file is not the artifact")
	}
}

func TestDecryptRefusesACopyWithNeitherASidecarNorADigest_1559(t *testing.T) {
	f := newDecryptFixture(t)
	code, _, stderr := runAll(t, "encryption", "decrypt", f.object, "--bundle", f.bundle, "--out", f.out)
	if code == exitOK {
		t.Fatalf("decrypt opened a copy with nothing to check it against")
	}
	if _, err := os.Stat(f.out); err == nil {
		t.Fatalf("a refused decrypt left %s behind", f.out)
	}
	if stderr == "" {
		t.Fatalf("the refusal said nothing")
	}
}
