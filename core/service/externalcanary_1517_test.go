package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
)

var identityOnAPage_1517 = regexp.MustCompile(`AGE-SECRET-KEY-(PQ-)?1[A-Z0-9]{20,}`)

func carriesKeyMaterial_1517(surface []byte, materials ...string) bool {
	if identityOnAPage_1517.Match(surface) {
		return true
	}
	for _, m := range materials {
		raw := []byte(strings.TrimSpace(m))
		for _, rendering := range []string{
			string(raw),
			base64.StdEncoding.EncodeToString(raw),
			base64.RawStdEncoding.EncodeToString(raw),
			base64.RawURLEncoding.EncodeToString(raw),
			hex.EncodeToString(raw),
		} {
			if bytes.Contains(surface, []byte(rendering)) {
				return true
			}
		}
	}
	return false
}

type externalSurface_1517 struct {
	name   string
	marker string
	bytes  []byte
}

func externalSurfaces_1517(t *testing.T) ([]externalSurface_1517, []string) {
	t.Helper()
	ctx := context.Background()
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBackedWithTheSet1514(t, f)
	refA, materialA := externalRefFile(t)
	refB, materialB := externalRefFile(t)
	pointAt1514(t, f, refA, false)
	rec, err := f.b.keys.RegisterExternal(ctx, refA, time.Now())
	if err != nil {
		t.Fatalf("registering the key %s yields: %v", refA, err)
	}
	k1 := rec.ID
	copyUnder1514(t, f, "under-k1.dump", k1)

	asJSON := func(v any) []byte {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	refusal := func(what string, err error) []byte {
		if err == nil {
			t.Fatalf("%s was accepted, so no refusal was captured", what)
		}
		return []byte(err.Error())
	}

	var out []externalSurface_1517
	_, err = f.b.SupersedeEncryptionKey(ctx, k1)
	out = append(out, externalSurface_1517{"the supersede refusal while a provider still yields the key", "key provider still yields", refusal("a supersede while the provider yields the key", err)})

	kept := pointAt1514(t, f, refB, true)
	out = append(out, externalSurface_1517{"the policy answer with the kept list", "previous_external_keys", asJSON(kept)})

	view, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, externalSurface_1517{"the policy read with the kept list", "previous_external_keys", asJSON(view)})

	_, err = f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA.String()}})
	out = append(out, externalSurface_1517{"the forget refusal naming the copies", "reencrypt --key", refusal("a forget while a copy is under the key", err)})

	_, err = f.b.RetireEncryptionKey(ctx, k1)
	out = append(out, externalSurface_1517{"the retire refusal for a key that is still active", "supersede", refusal("a retire of an active external key", err)})

	superseded, err := f.b.SupersedeEncryptionKey(ctx, k1)
	if err != nil {
		t.Fatalf("supersede after the provider moved: %v", err)
	}
	out = append(out, externalSurface_1517{"the supersede answer", k1, asJSON(superseded)})

	_, err = f.b.RetireEncryptionKey(ctx, k1)
	out = append(out, externalSurface_1517{"the retire refusal naming the copies", "ACTIVE", refusal("a retire while a copy is under the key", err)})

	keys, err := f.b.ListEncryptionKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, externalSurface_1517{"the key list with its reasons", k1, asJSON(keys)})

	var events []string
	for _, line := range strings.Split(f.log.String(), "\n") {
		if strings.Contains(line, `"event":"key_superseded"`) || strings.Contains(line, `"event":"key_retired"`) {
			events = append(events, line)
		}
	}
	out = append(out, externalSurface_1517{"the key_superseded and key_retired log rows", "key_superseded", []byte(strings.Join(events, "\n"))})
	out = append(out, externalSurface_1517{"the whole log stream", "key", f.log.Bytes()})
	return out, []string{materialA, materialB}
}

func TestNoKeyMaterialReachesTheExternalKeyLifecycleSurfaces_1517(t *testing.T) {
	surfaces, materials := externalSurfaces_1517(t)
	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			if !bytes.Contains(s.bytes, []byte(s.marker)) {
				t.Fatalf("the collector reached nothing on this surface: %q is not in %q", s.marker, s.bytes)
			}
			if carriesKeyMaterial_1517(s.bytes, materials...) {
				t.Errorf("key material on this surface:\n%s", s.bytes)
			}
		})
	}
}

func TestTheExternalKeyLifecycleDetectorCanFail_1517(t *testing.T) {
	surfaces, materials := externalSurfaces_1517(t)
	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			planted := append(bytes.Clone(s.bytes), []byte(" "+strings.TrimSpace(materials[0]))...)
			if !carriesKeyMaterial_1517(planted, materials...) {
				t.Errorf("a key's own text planted on this surface was not seen")
			}
			encoded := append(bytes.Clone(s.bytes), []byte(" "+base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(materials[1]))))...)
			if !carriesKeyMaterial_1517(encoded, materials...) {
				t.Errorf("a key's own text, base64 encoded and planted on this surface, was not seen")
			}
		})
	}
}
