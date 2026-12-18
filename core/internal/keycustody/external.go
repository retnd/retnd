package keycustody

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"strings"

	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/secretref"
)

// Resolvability is the probe's three-way answer about a key: whether a
// reference is declared, and if so whether it currently yields material.
// It is never the material.
type Resolvability int

const (
	// NotDeclared: no reference and no managed key id names a key at all.
	NotDeclared Resolvability = iota

	// Unreachable: a key is declared and, right now, cannot be resolved.
	// Probe.Reason says why in secretref's own words, which name the
	// source (a path, a variable, an executable) and never its content.
	Unreachable

	// Resolves: the declared key yielded material just now. The material
	// was discarded as soon as that was known.
	Resolves
)

// String renders the state as the word an operator reads.
func (r Resolvability) String() string {
	switch r {
	case NotDeclared:
		return "not_declared"
	case Unreachable:
		return "unreachable"
	case Resolves:
		return "resolves"
	default:
		return fmt.Sprintf("resolvability_%d", int(r))
	}
}

// MarshalText renders the state for JSON as the same word.
func (r Resolvability) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// Probe is one resolvability answer. It carries the reference DESCRIPTION
// (secretref.Ref.String, or "managed key <id>") because that is what the
// journal, the activity feed and the recovery sidecar record, and it is
// built so that it cannot carry anything else.
type Probe struct {
	State  Resolvability `json:"state"`
	Source string        `json:"source"`
	Reason string        `json:"reason,omitempty"`
}

// String renders the probe as one line.
func (p Probe) String() string {
	if p.Reason == "" {
		return p.State.String() + " (" + p.Source + ")"
	}
	return p.State.String() + " (" + p.Source + "): " + p.Reason
}

func ProbeExternal(ctx context.Context, ref secretref.Ref) Probe {
	if ref.IsZero() {
		return Probe{State: NotDeclared, Source: ref.String()}
	}
	err := WithExternalKey(ctx, ref, func([]byte) error { return nil })
	if err != nil {
		return Probe{State: Unreachable, Source: ref.String(), Reason: err.Error()}
	}
	return Probe{State: Resolves, Source: ref.String()}
}

func DiagnoseExternal(ctx context.Context, ref secretref.Ref) Probe {
	if ref.IsZero() {
		return Probe{State: NotDeclared, Source: ref.String()}
	}
	secret, err := secretref.Resolve(ctx, ref)
	if err != nil {
		return Probe{State: Unreachable, Source: ref.String(), Reason: withholdKeys(err.Error())}
	}
	key := []byte(secret.Reveal())
	zero(key)
	return Probe{State: Resolves, Source: ref.String()}
}

const withheldKey = "[a key was here and is withheld]"

var nonSpace = regexp.MustCompile(`\S+`)

func withholdKeys(text string) string {
	return nonSpace.ReplaceAllStringFunc(text, func(token string) string {
		core := strings.Trim(token, "()[]{}<>,;:'\"`")
		for _, candidate := range []string{token, core} {
			if candidate == "" {
				continue
			}
			for _, suite := range copycrypt.Suites() {
				if _, err := suite.Recipient([]byte(candidate)); err == nil {
					return strings.Replace(token, candidate, withheldKey, 1)
				}
			}
		}
		return token
	})
}

func WithExternalKey(ctx context.Context, ref secretref.Ref, fn func(key []byte) error) error {
	if s, ok := ctx.Value(sessionKey{}).(*session); ok && len(ref.Command) > 0 {
		if key, cached, err := s.resolve(ctx, ref); cached {
			if err != nil {
				return err
			}
			defer zero(key)
			return secretref.Brief(fn(key))
		}
	}
	secret, err := secretref.Resolve(ctx, ref)
	if err != nil {
		return secretref.Brief(err)
	}
	key := []byte(secret.Reveal())
	defer zero(key)
	return secretref.Brief(fn(key))
}

// Provider is the per-set key_provider in runtime form: a managed key by id
// or an external reference, and exactly one. The External field is
// secretref.Ref itself rather than a type shaped like it, so
// secretref's TestRefFieldSetMatchesTheConfiguredOnes keeps covering the
// only shape an external key can be declared in.
//
// #989's config type for key_provider resolves to this; the wiring is the
// service's, and this package takes the resolved value.
type Provider struct {
	Managed  string
	External secretref.Ref
}

// Describe names the provider the way every durable surface records it:
// a key id or a reference description, never material.
func (p Provider) Describe() string {
	switch {
	case p.Managed != "" && !p.External.IsZero():
		return "managed key " + p.Managed + " and external key from " + p.External.String()
	case p.Managed != "":
		return "managed key " + p.Managed
	case !p.External.IsZero():
		return "external key from " + p.External.String()
	default:
		return "no key provider"
	}
}

// String renders Describe, so a Provider in an error or a log line is the
// description. MarshalJSON does the same for the reasons secretref.Ref's
// four renderers give.
func (p Provider) String() string { return p.Describe() }

// MarshalJSON renders the description.
func (p Provider) MarshalJSON() ([]byte, error) {
	//nolint:wrapcheck // marshalling a string cannot fail for a reason a caller can act on
	return json.Marshal(p.Describe())
}

// SetPolicy is what one backup set has resolved to under
// retained_copy_encryption: whether encrypted copies are required, and
// through which provider. Required is false for both `off` and an
// `inherit` that resolved to off; the distinction is config's and does not
// reach here.
type SetPolicy struct {
	Set      string
	Required bool
	Provider Provider

	// Managed says the set's provider is the managed key. Provider.Managed
	// is then the active key's id, and empty means no managed key is active,
	// which AlertConditions says in those words instead of "no key provider
	// is declared" (#1294). A caller that sets only Provider.Managed, as
	// every caller did before, gets the behaviour it always had.
	Managed bool
}

// zero overwrites b in place, with the KeepAlive secretref's own zero uses
// so the compiler cannot elide the writes.
func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
	runtime.KeepAlive(b)
}
