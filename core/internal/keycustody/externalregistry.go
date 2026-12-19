package keycustody

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/secretref"
)

// External keys as registry entries (#1292).
//
// An external key is a row in the same encryption_keys table a managed key
// uses, with provider "external" and the recipient the reference resolved to.
// That is all the per-copy record needs (placement_encryption.key_id points
// at it), so re-home, verify and scrub, which already take a key id, are
// unchanged. The row holds no reference text and no material: the reference
// is config's, and a command reference can carry arguments that do not belong
// in a journal read by support exports.
//
// The id is derived from the recipient, so the same key reached through two
// references, or after a restart or a catalog rebuild, is one row.

var (
	// ErrExternalKeyUnresolvable is WithKey's refusal for an external key id
	// when no declared reference currently yields a key with the recorded
	// recipient. The callback is not called. The message names the
	// references tried (their descriptions) and secretref's own reasons,
	// never any material.
	ErrExternalKeyUnresolvable = errors.New("keycustody: no declared external reference currently yields the key recorded for this id")

	// ErrExternalKeyNotExportable is Export's refusal for an external key: a
	// bundle is the one moment material leaves the host, and an operator's
	// own key is already the operator's.
	ErrExternalKeyNotExportable = errors.New("keycustody: an external key is held by its operator and is not exported in a bundle")

	ErrManagedKeySupersede = errors.New("keycustody: a managed key is superseded by a rotation, not by supersede")
	ErrKeyNotSupersedable  = errors.New("keycustody: the key is not in a state that can be superseded")
	ErrKeyStillWritten     = errors.New("keycustody: a key provider still yields this key, so new copies would be written under it")
	ErrWriterUnresolvable  = errors.New("keycustody: a key provider could not be resolved")
)

// UseExternalRefs tells the store where the external references are declared.
// fn is called on every resolution, so a configuration reload is seen
// without reopening the store.
func (s *Store) UseExternalRefs(fn func() []secretref.Ref) { s.externals = fn }

// externalKeyID is "x" and sixteen hex digits of SHA-256 over the recipient:
// stable for the key, and told apart from a managed key's "k" id.
func externalKeyID(recipient string) string {
	sum := sha256.Sum256([]byte("retnd external key\x00" + recipient))
	return "x" + hex.EncodeToString(sum[:8])
}

// externalRecipient resolves ref and derives the recipient of the key it
// yields, and the suite that key belongs to. The material never leaves the
// callback.
func (s *Store) externalRecipient(ctx context.Context, ref secretref.Ref) (recipient, suiteID string, err error) {
	err = WithExternalKey(ctx, ref, func(key []byte) error {
		r, id, err := s.recipientOfAnySuite(key)
		recipient, suiteID = r, id
		return err
	})
	if err != nil {
		s.forgetExternalSuite(ref)
		s.noteExternalRefFailed(ref, err)
		return recipient, suiteID, err
	}
	s.noteExternalSuite(ref, suiteID)
	s.noteExternalResolved(ref, externalKeyID(recipient))
	return recipient, suiteID, nil
}

// ExternalKeySuite resolves ref and reports the suite of the key it yields,
// writing nothing: no registry row, no file. It is for an explicit write
// (the policy patch), never a read surface, because resolving a command
// reference runs the operator's command; a read takes
// LastExternalKeySuite instead (EPIC T, #1315). The material never leaves
// the callback.
func (s *Store) ExternalKeySuite(ctx context.Context, ref secretref.Ref) (string, error) {
	_, suiteID, err := s.externalRecipient(ctx, ref)
	return suiteID, err
}

func (s *Store) ExternalKeyID(ctx context.Context, ref secretref.Ref) (string, error) {
	recipient, _, err := s.externalRecipient(ctx, ref)
	if err != nil {
		return "", err
	}
	return externalKeyID(recipient), nil
}

// RegisterExternal resolves ref, checks the key is one the format can open,
// and returns its registry row, adding it when it is not there yet. It is
// idempotent per key. Nothing is written for a reference that does not
// resolve or does not yield a key of the format.
func (s *Store) RegisterExternal(ctx context.Context, ref secretref.Ref, now time.Time) (KeyRecord, error) {
	recipient, suiteID, err := s.externalRecipient(ctx, ref)
	if err != nil {
		return KeyRecord{}, err
	}
	id := externalKeyID(recipient)
	if rec, err := s.record(ctx, id); err == nil {
		return rec, nil
	} else if !errors.Is(err, ErrUnknownKey) {
		return KeyRecord{}, err
	}
	rec := KeyRecord{ID: id, Provider: ProviderExternal, Recipient: recipient, Created: now.UTC(), Status: StatusActive, SuiteID: suiteID}
	if err := s.registry.AddKey(ctx, rec, ""); err != nil {
		if errors.Is(err, ErrDuplicateKey) {
			// Another writer registered the same key between the read and the
			// write; it is the same row.
			return s.record(ctx, id)
		}
		return KeyRecord{}, err
	}
	return rec, nil
}

type Writer struct {
	Name string
	Ref  secretref.Ref
	Fix  string
}

func (s *Store) SupersedeExternal(ctx context.Context, id string, writers []Writer) (KeyRecord, bool, error) {
	rec, err := s.record(ctx, id)
	if err != nil {
		return KeyRecord{}, false, err
	}
	if rec.Provider != ProviderExternal {
		return rec, false, fmt.Errorf("%w: %s is a managed key, and `retnd encryption key rotate` supersedes a managed key", ErrManagedKeySupersede, id)
	}
	switch rec.Status {
	case StatusSuperseded:
		return rec, false, nil
	case StatusRetired:
		at := "an earlier time"
		if rec.Retired != nil {
			at = rec.Retired.UTC().Format(time.RFC3339)
		}
		return rec, false, fmt.Errorf("%w: %s was retired at %s", ErrKeyNotSupersedable, id, at)
	}
	for _, w := range writers {
		if w.Ref.IsZero() {
			continue
		}
		recipient, _, err := s.externalRecipient(ctx, w.Ref)
		if err != nil {
			return rec, false, fmt.Errorf("%w: %s (%s): %v; could not check, so nothing was changed", ErrWriterUnresolvable, w.Name, w.Ref, err)
		}
		if externalKeyID(recipient) == id {
			return rec, false, fmt.Errorf("%w: %s (%s) still yields key %s; point it at the new key first: %s", ErrKeyStillWritten, w.Name, w.Ref, id, w.Fix)
		}
	}
	changed, err := s.registry.Supersede(ctx, id)
	if err != nil {
		return rec, false, err
	}
	rec, err = s.record(ctx, id)
	return rec, changed, err
}

// withExternalRecord hands fn the material of external key rec through the
// first declared reference that yields a key deriving rec's recipient. fn is
// called at most once, only for a matching key, and never when none matches.
func (s *Store) withExternalRecord(ctx context.Context, rec KeyRecord, fn func(key []byte) error) error {
	var refs []secretref.Ref
	if s.externals != nil {
		refs = s.externals()
	}
	var tried []string
	for _, ref := range refs {
		if ref.IsZero() {
			continue
		}
		matched := false
		var fnErr error
		var yielded, yieldedSuite string
		err := WithExternalKey(ctx, ref, func(key []byte) error {
			f, err := s.formatOf(rec.SuiteID)
			if err != nil {
				return err
			}
			recipient, err := f.Recipient(key)
			if err != nil || recipient != rec.Recipient {
				if r, suite, err := s.recipientOfAnySuite(key); err == nil {
					yielded, yieldedSuite = externalKeyID(r), suite
				}
				return errExternalNoMatch
			}
			matched = true
			fnErr = fn(key)
			return fnErr
		})
		switch {
		case matched:
			s.noteExternalResolved(ref, rec.ID)
			return err
		case errors.Is(err, errExternalNoMatch):
			if yielded != "" {
				s.noteExternalSuite(ref, yieldedSuite)
				s.noteExternalResolved(ref, yielded)
			}
			tried = append(tried, ref.String()+": yields a different key")
		default:
			tried = append(tried, ref.String()+": "+err.Error())
		}
	}
	failure := fmt.Errorf("%w: %s (no external reference is declared)", ErrExternalKeyUnresolvable, rec.ID)
	if len(tried) > 0 {
		failure = fmt.Errorf("%w: %s (%s)", ErrExternalKeyUnresolvable, rec.ID, strings.Join(tried, "; "))
	}
	s.noteExternalCheck(rec.ID, failure)
	return failure
}

// UnreadableExternalKeys lists the external keys, not retired, that no
// declared reference currently yields, each with the reason in secretref's
// own words (the references' descriptions, never material). The row stores no
// reference, so this is the only way to learn that a dropped reference has
// stranded a key (#1304). It resolves each key's references. Managed keys
// are never listed.
func (s *Store) UnreadableExternalKeys(ctx context.Context) (map[string]string, error) {
	keys, err := s.registry.Keys(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, k := range keys {
		if k.Provider != ProviderExternal || k.Status == StatusRetired {
			continue
		}
		if err := s.withExternalRecord(ctx, k, func([]byte) error { return nil }); err != nil {
			out[k.ID] = err.Error()
		}
	}
	return out, nil
}

var errExternalNoMatch = errors.New("keycustody: reference yields a different key")
