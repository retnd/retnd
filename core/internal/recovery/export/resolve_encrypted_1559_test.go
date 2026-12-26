package export

import (
	"errors"
	"testing"

	"github.com/retnd/retnd/core/internal/archive"
)

func encCopy1559(medium string) Copy {
	return Copy{Medium: medium, Active: true, Access: archive.Immediate, Encryption: &CopyEncryption{KeyID: "k-" + medium, SuiteID: "age/v1"}}
}

func TestOnlyEncryptedCopiesResolveToARefusalThatNamesTheKey_1559(t *testing.T) {
	_, err := Resolve([]Copy{encCopy1559("zeta"), encCopy1559("alpha")}, ResolveRequest{AcknowledgeCost: true})
	var ref *EncryptedRefusal
	if !errors.Is(err, ErrCopyEncrypted) || !errors.As(err, &ref) || ref.Medium != "alpha" || ref.KeyID != "k-alpha" {
		t.Fatalf("err = %v, want the refusal for the lowest medium id", err)
	}
}

func TestAPlaintextCopyBeatsEveryEncryptedOne_1559(t *testing.T) {
	plain := Copy{Medium: "warm", Active: true, Access: archive.Immediate}
	res, err := Resolve([]Copy{encCopy1559("a"), plain}, ResolveRequest{AcknowledgeCost: true})
	if err != nil || res.Copy.Medium != "warm" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

func TestAResolutionBesideAnEncryptedCopyNamesTheLowestOne_1559(t *testing.T) {
	plain := Copy{Medium: "warm", Active: true, Access: archive.Immediate}
	res, err := Resolve([]Copy{encCopy1559("zeta"), plain, encCopy1559("alpha")}, ResolveRequest{AcknowledgeCost: true})
	if err != nil || res.Alternative == nil || res.Alternative.Medium != "alpha" || res.Alternative.KeyID != "k-alpha" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	alone, err := Resolve([]Copy{plain}, ResolveRequest{AcknowledgeCost: true})
	if err != nil || alone.Alternative != nil {
		t.Fatalf("a backup with no encrypted copy has an alternative: %+v, %v", alone, err)
	}
}

func TestNamingAnEncryptedCopyIsRefused_1559(t *testing.T) {
	plain := Copy{Medium: "warm", Active: true, Access: archive.Immediate}
	_, err := Resolve([]Copy{encCopy1559("a"), plain}, ResolveRequest{Copy: "a", AcknowledgeCost: true})
	if !errors.Is(err, ErrCopyEncrypted) {
		t.Fatalf("err = %v", err)
	}
}

func TestAnInactiveEncryptedCopyIsNotAnEncryptedRefusal_1559(t *testing.T) {
	c := encCopy1559("a")
	c.Active = false
	if _, err := Resolve([]Copy{c}, ResolveRequest{}); !errors.Is(err, ErrNoCopy) {
		t.Fatalf("err = %v, want %v", err, ErrNoCopy)
	}
}
