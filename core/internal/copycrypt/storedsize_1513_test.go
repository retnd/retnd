package copycrypt_test

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/retnd/retnd/core/internal/copycrypt"
)

func TestStoredSizeIsPlaintextPlusTheSuiteOverhead_1513(t *testing.T) {
	sizes := []int{0, 1, chunk - 1, chunk, chunk + 1, 3 << 20}
	for _, suite := range copycrypt.Suites() {
		_, recipient, err := suite.Generate()
		if err != nil {
			t.Fatalf("%s: Generate: %v", suite.ID(), err)
		}
		for _, n := range sizes {
			plain := make([]byte, n)
			s, err := copycrypt.EncryptToStaging(context.Background(), filepath.Join(t.TempDir(), "staging"), "artifact.bin", bytes.NewReader(plain), suite, recipient, sum(plain))
			if err != nil {
				t.Fatalf("%s, %d zero bytes: EncryptToStaging: %v", suite.ID(), n, err)
			}
			ct := read(t, s.Path)
			chunks := (n + chunk - 1) / chunk
			if chunks == 0 {
				chunks = 1
			}
			want := headerEnd(t, ct) + nonceLen + n + 16*chunks
			if len(ct) != want || s.StoredSize != int64(want) {
				t.Errorf("%s, %d zero bytes: stored %d bytes (recorded %d), want %d: header, nonce, plaintext and one 16-byte tag per chunk, so nothing compressed it", suite.ID(), n, len(ct), s.StoredSize, want)
			}
		}
	}
}
