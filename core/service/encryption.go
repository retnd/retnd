package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/cliecho"
	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/secretref"
	"github.com/retnd/retnd/core/internal/state"
)

// Retained-copy encryption, the operator surface (#993, FR-59, FR-63, FR-64,
// FR-66). Every CLI verb under `retnd encryption` and every
// /api/v1/encryption route lands on one of the methods here, so a refusal
// has one author and the two surfaces cannot word it differently.
//
// # Shapes
//
// The methods take and return core/apicontract's own types. That is not
// laziness: the CLI's --json prints the same object the API returns, and a
// second Go shape between them is where a field would be renamed on one side
// and not the other.
//
// # The write-only rule
//
// A key reference goes IN as {file | env | command} and comes OUT as a
// description only (secretref.Ref.String, which renders a command as its
// executable without arguments). The reference type has no UnmarshalJSON on
// purpose, so a value read back from a response is a sentence, and the one
// place a reference can be declared stays the request body and config.yaml.
// Nothing here returns key material except ExportRecoveryBundle, which is the
// one explicit carrier the key store defines (keycustody.Bundle).
//
// # What is deliberately not here
//
// No progress stage for encrypting or decrypt-verifying: the stage list is a
// published contract and adding to it is an owner decision. Decrypt-verify
// rides the existing scrub operation (kind scrub, same cancel route), whose
// byte counter is bytes_read.

var (
	// ErrEncryptionKeyUnresolvable refuses a decrypt-verify whose recorded
	// key cannot be resolved right now, before any byte is read from a
	// medium that may bill for egress.
	ErrEncryptionKeyUnresolvable = errors.New("service: the key this copy was encrypted under cannot be resolved")
)

var (
	// ErrEncryptionKeyNotFound, ErrEncryptionKeyInUse and ErrEncryptionKeyState
	// classify the key store's and placement's refusals for the API without
	// changing their words: a refusal that carries one of these prints as the
	// underlying error, whole, on the terminal and in the route's body.
	ErrEncryptionKeyNotFound = errors.New("service: no managed key with this id")
	ErrEncryptionKeyInUse    = errors.New("service: the key is still needed")
	ErrEncryptionKeyState    = errors.New("service: the key is not in a state that allows this")
)

// refusal is err under a class, printing as err.
type refusal struct{ kind, err error }

func (r *refusal) Error() string        { return r.err.Error() }
func (r *refusal) Unwrap() error        { return r.err }
func (r *refusal) Is(target error) bool { return target == r.kind }

func classifyEncryption(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, keycustody.ErrUnknownKey):
		return &refusal{ErrEncryptionKeyNotFound, err}
	case errors.Is(err, placement.ErrKeyInUse), errors.Is(err, placement.ErrKeyStillActive), errors.Is(err, keycustody.ErrKeyStillWritten):
		return &refusal{ErrEncryptionKeyInUse, err}
	case errors.Is(err, keycustody.ErrManagedKeySupersede), errors.Is(err, keycustody.ErrKeyNotSupersedable):
		return &refusal{ErrEncryptionKeyState, err}
	case errors.Is(err, keycustody.ErrWriterUnresolvable):
		return &refusal{ErrEncryptionKeyUnresolvable, err}
	case errors.Is(err, keycustody.ErrActiveKeyExists), errors.Is(err, keycustody.ErrNoActiveKey), errors.Is(err, keycustody.ErrNoSuchExport), errors.Is(err, keycustody.ErrExternalKeyNotExportable),
		errors.Is(err, keycustody.ErrUnknownSuite), errors.Is(err, keycustody.ErrRetiredSuite):
		return &refusal{ErrEncryptionKeyState, err}
	}
	return err
}

// configProvider turns a request's provider into the schema's.
func configProvider(p *apicontract.EncryptionKeyProvider) *config.RetainedCopyKeyProvider {
	if p == nil {
		return nil
	}
	out := &config.RetainedCopyKeyProvider{Managed: p.Managed}
	if p.External != nil {
		out.External = &config.SecretSource{File: p.External.File, Env: p.External.Env, Command: append([]string(nil), p.External.Command...)}
	}
	return out
}

// providerState is a provider as it is read back: its kind and its source
// description, nothing a reference could be rebuilt from.
func providerState(p config.RetainedCopyKeyProvider, lastKey func(secretref.Ref) string) apicontract.EncryptionKeyProviderState {
	switch p.Kind() {
	case config.KeyProviderManaged:
		return apicontract.EncryptionKeyProviderState{Kind: config.KeyProviderManaged}
	case config.KeyProviderExternal:
		out := apicontract.EncryptionKeyProviderState{Kind: config.KeyProviderExternal, Source: p.ExternalRef().String()}
		if lastKey != nil {
			out.LastKeyID = lastKey(p.ExternalRef())
		}
		return out
	default:
		return apicontract.EncryptionKeyProviderState{Kind: "none"}
	}
}

// SatisfiedByRepository is EncryptionSetPolicy.SatisfiedBy for a kopia-engine
// set, and SatisfiedByRepositoryStatement is the sentence every surface says
// for it. The web UI draws the same sentence (SetEncryptionCard.tsx), and a
// test pins the two together (#1296, ADR 0028 decision 4). Both have two
// readers: setPolicyOf and the CLI's `encryption policy show`.
const (
	SatisfiedByRepository          = "repository"
	SatisfiedByRepositoryStatement = "This set's repository is already encrypted by the kopia engine under its repository passphrase. Required on such a set is satisfied by that and layers nothing."
)

func setPolicyOf(sourceName string, bs config.BackupSet, lastKey func(secretref.Ref) string) apicontract.EncryptionSetPolicy {
	out := apicontract.EncryptionSetPolicy{
		BackupSetID:          sourceName + "/" + bs.Name,
		Mode:                 config.RetainedCopyEncryptionInherit,
		EffectiveMode:        bs.RetainedCopyEncryption.Mode,
		IsOverride:           bs.RetainedCopyEncryptionIsOverride(),
		KeyProvider:          providerState(config.RetainedCopyKeyProvider{}, nil),
		EffectiveKeyProvider: providerState(bs.RetainedCopyEncryption.KeyProvider, lastKey),
	}
	if bs.Engine == model.EngineKopia {
		out.SatisfiedBy = SatisfiedByRepository
	}
	if o, declared := bs.DeclaredRetainedCopyEncryption(); declared {
		if o.Mode != "" {
			out.Mode = o.Mode
		}
		if o.KeyProvider != nil {
			out.KeyProvider = providerState(*o.KeyProvider, lastKey)
		}
	}
	return out
}

func encryptionPolicyOf(cfg *config.Config, lastKey func(secretref.Ref) string) apicontract.EncryptionPolicy {
	out := apicontract.EncryptionPolicy{
		Mode:            cfg.RetainedCopyEncryption.Mode,
		KeyProvider:     providerState(config.RetainedCopyKeyProvider{}, nil),
		Sets:            []apicontract.EncryptionSetPolicy{},
		SuiteConfigured: config.RetainedCopyEncryptionSuiteDefault,
	}
	if blk, declared := cfg.DeclaredRetainedCopyEncryption(); declared && blk.KeyProvider != nil {
		out.KeyProvider = providerState(*blk.KeyProvider, lastKey)
	}
	if id, pinned := cfg.RetainedCopyEncryption.PinnedSuite(); pinned {
		out.SuiteConfigured = id
	}
	for _, src := range cfg.Sources {
		for _, bs := range src.BackupSets {
			out.Sets = append(out.Sets, setPolicyOf(src.Name, bs, lastKey))
		}
	}
	return out
}

// EncryptionPolicy is GET /encryption/policy: the deployment's mode and key
// provider, and what every backup set resolves to and why.
func (b *BackupService) EncryptionPolicy(ctx context.Context) (apicontract.EncryptionPolicy, error) {
	b.keys.recheckLocalReferences(ctx)
	return b.policyAnswer(ctx, b.state.Load().inner.Config), nil
}

// policyAnswer is encryptionPolicyOf with the suite new copies go under
// right now (ADR 0033 D4): the pinned suite; or for the default policy, the
// suite of the deployment's external key when its provider is external, or
// the active managed key's suite, or the build's default when there is no
// active key. A managed provider reads the registry; an external one takes
// the suite custody saw the last time it resolved the reference (the alert
// tick's probe, a registration, a patch). A read re-resolves file
// and env references (recheckLocalReferences) and never a command reference,
// which would run the operator's command on every Settings load (the rule
// app/health.go states for health).
func (b *BackupService) policyAnswer(ctx context.Context, cfg *config.Config) apicontract.EncryptionPolicy {
	out := encryptionPolicyOf(cfg, b.keys.lastExternalKeyID)
	out.Suite = b.effectiveSuite(ctx, cfg.RetainedCopyEncryption)
	for i, ref := range cfg.RetainedCopyEncryption.PreviousExternalKeys {
		out.PreviousExternalKeys = append(out.PreviousExternalKeys, apicontract.EncryptionKeptReference{Index: i, Source: ref.String(), LastKeyID: b.keys.lastExternalKeyID(ref)})
	}
	return out
}

// effectiveSuite is the suite a copy under policy is written in.
//
// For an external provider whose reference has not been resolved yet in
// this process, or did not resolve, the answer is empty: naming a suite
// would be a claim nothing stands behind.
func (b *BackupService) effectiveSuite(ctx context.Context, policy config.RetainedCopyEncryption) string {
	if id, pinned := policy.PinnedSuite(); pinned {
		return id
	}
	if policy.KeyProvider.External != nil {
		if b.keys == nil {
			return ""
		}
		suite, _ := b.keys.LastExternalKeySuite(policy.KeyProvider.ExternalRef())
		return suite
	}
	if suite, ok := b.activeKeySuite(ctx); ok {
		return suite
	}
	return copycrypt.Default().ID()
}

// externalKeySuite resolves ref (registering nothing) and is the suite of
// the key it yields, and false when it does not resolve. Only the policy
// patch, an explicit write, calls it.
func (b *BackupService) externalKeySuite(ctx context.Context, ref secretref.Ref) (string, bool) {
	if b.keys == nil {
		return "", false
	}
	suite, err := b.keys.ExternalKeySuite(ctx, ref)
	if err != nil {
		return "", false
	}
	return suite, true
}

// activeKeySuite is the active managed key's suite, and false when there is
// no active managed key (or the registry cannot be read, which reads as
// none: this is an answer for a surface, and the engine decides for itself).
func (b *BackupService) activeKeySuite(ctx context.Context) (string, bool) {
	if b.keys == nil {
		return "", false
	}
	rec, ok, err := b.keys.Active(ctx)
	if err != nil || !ok {
		return "", false
	}
	if rec.SuiteID == "" {
		return keycustody.AgeFormatID, true
	}
	return rec.SuiteID, true
}

// ListEncryptionSuites is GET /encryption/suites: every suite this build has,
// with its one sentence and how many active copies and live keys are under
// it. It reads the journal only, so a deployment that encrypts nothing
// answers with zero counts and no key directory is created.
func (b *BackupService) ListEncryptionSuites(ctx context.Context) (apicontract.ListEncryptionSuitesResponse, error) {
	copies, err := b.journal.ActiveEncryptedCopiesBySuite(ctx)
	if err != nil {
		return apicontract.ListEncryptionSuitesResponse{}, err
	}
	keysBySuite := map[string]int{}
	if b.keys != nil {
		recs, err := b.keys.Keys(ctx)
		if err != nil {
			return apicontract.ListEncryptionSuitesResponse{}, err
		}
		for _, k := range recs {
			if k.Status == keycustody.StatusRetired {
				continue
			}
			suite := k.SuiteID
			if suite == "" {
				suite = keycustody.AgeFormatID
			}
			keysBySuite[suite]++
		}
	}
	out := apicontract.ListEncryptionSuitesResponse{Suites: []apicontract.EncryptionSuite{}}
	def := copycrypt.Default().ID()
	for _, s := range copycrypt.Suites() {
		out.Suites = append(out.Suites, apicontract.EncryptionSuite{
			ID: s.ID(), Version: s.Version(), Status: string(s.Status()), Default: s.ID() == def,
			Describe: string(s.Describe()), ActiveCopies: copies[s.ID()], Keys: keysBySuite[s.ID()],
			RetirementVersion: copycrypt.RetiredIn(s),
		})
	}
	return out, nil
}

// PatchEncryptionPolicy is PATCH /encryption/policy: the named fields change
// and the rest stay. It runs the same config.Validate a hand-edited
// config.yaml goes through at boot, so `required` with no provider is
// refused with the words Load would use.
func (b *BackupService) PatchEncryptionPolicy(ctx context.Context, req apicontract.EncryptionPolicyPatch) (_ apicontract.EncryptionPolicy, err error) {
	defer func() { err = classifyEncryption(err) }()
	if req.Mode == "" && req.KeyProvider == nil && req.Suite == "" && req.ForgetPrevious == nil {
		return apicontract.EncryptionPolicy{}, fmt.Errorf("%w: the patch names neither a mode, a key provider, a suite nor a kept reference to forget", ErrInvalidRequest)
	}
	if req.KeepPrevious && req.KeyProvider == nil {
		return apicontract.EncryptionPolicy{}, fmt.Errorf("%w: keep_previous keeps the reference a new key_provider replaces, and the patch names no key_provider", ErrInvalidRequest)
	}
	ctx, end := keycustody.WithResolutionSession(ctx)
	defer end()
	if req.ForgetPrevious != nil {
		if !b.runOnce.TryLock() {
			return apicontract.EncryptionPolicy{}, fmt.Errorf("%w: a backup cycle is in progress, and a copy it is writing cannot be counted yet; try again when it ends", ErrOperationAlreadyRunning)
		}
		defer b.runOnce.Unlock()
		releaseCopies, err := b.holdCopyingStill()
		if err != nil {
			return apicontract.EncryptionPolicy{}, err
		}
		defer releaseCopies()
	}
	var kept, named *secretref.Ref
	cfg, err := b.writeEncryptionConfig(func(cfg *config.Config) error {
		blk, _ := cfg.DeclaredRetainedCopyEncryption()
		if req.Mode != "" {
			blk.Mode = req.Mode
		}
		if req.KeyProvider != nil {
			next := configProvider(req.KeyProvider)
			if req.KeepPrevious {
				if blk.KeyProvider == nil || blk.KeyProvider.External == nil {
					return fmt.Errorf("%w: keep_previous keeps an external reference, and the provider this patch replaces is not one", ErrInvalidRequest)
				}
				blk.PreviousExternalKeys = keepReference(blk.PreviousExternalKeys, *blk.KeyProvider.External)
				kept = referenceOf(*blk.KeyProvider.External)
			}
			blk.KeyProvider = next
			if next.External != nil {
				blk.PreviousExternalKeys = dropReference(blk.PreviousExternalKeys, *next.External)
				named = referenceOf(*next.External)
			}
		}
		if req.Suite != "" {
			blk.Suite = req.Suite
		}
		if f := req.ForgetPrevious; f != nil {
			kept, err := b.forgetPrevious(ctx, cfg, blk.PreviousExternalKeys, *f)
			if err != nil {
				return err
			}
			blk.PreviousExternalKeys = kept
		}
		cfg.SetDeclaredRetainedCopyEncryption(blk)
		return nil
	})
	if err != nil {
		return apicontract.EncryptionPolicy{}, err
	}
	b.resolveReferences(ctx, kept, named)
	out := b.policyAnswer(ctx, cfg)
	// A pinned suite with no active key of it: copies are refused until the
	// operator gets one. The patch says so and changes no key, so a suite
	// change is never a key minted behind the operator's back (ADR 0033 D4,
	// #1315). For a managed provider the remedy is a rotation into the suite,
	// and the answer carries the exact command. For an external provider no
	// rotation here can help: the operator points the reference at a key of
	// the suite, so rotation_needed is said and rotate_command stays empty.
	if id, pinned := cfg.RetainedCopyEncryption.PinnedSuite(); pinned {
		if kp := cfg.RetainedCopyEncryption.KeyProvider; kp.External != nil {
			if have, ok := b.externalKeySuite(ctx, kp.ExternalRef()); !ok || have != id {
				out.RotationNeeded = true
			}
		} else if have, ok := b.activeKeySuite(ctx); !ok || have != id {
			out.RotationNeeded = true
			out.RotateCommand = cliecho.Binary + " encryption key rotate --suite " + id
		}
	}
	return out, nil
}

// ResetEncryptionPolicy is POST /encryption/policy/reset: the deployment's
// block is removed, which resolves to off with no provider and writes the
// bytes a configuration that never mentioned the key would have.
func (b *BackupService) ResetEncryptionPolicy(ctx context.Context, req apicontract.EncryptionPolicyReset) (_ apicontract.EncryptionPolicy, err error) {
	defer func() { err = classifyEncryption(err) }()
	ctx, end := keycustody.WithResolutionSession(ctx)
	defer end()
	if !b.runOnce.TryLock() {
		return apicontract.EncryptionPolicy{}, fmt.Errorf("%w: a backup cycle is in progress, and a copy it is writing cannot be counted yet; try again when it ends", ErrOperationAlreadyRunning)
	}
	defer b.runOnce.Unlock()
	releaseCopies, err := b.holdCopyingStill()
	if err != nil {
		return apicontract.EncryptionPolicy{}, err
	}
	defer releaseCopies()
	cfg, err := b.writeEncryptionConfig(func(cfg *config.Config) error {
		blk, _ := cfg.DeclaredRetainedCopyEncryption()
		dropped := slices.Clone(blk.PreviousExternalKeys)
		if blk.KeyProvider != nil && blk.KeyProvider.External != nil {
			dropped = append(dropped, *blk.KeyProvider.External)
		}
		if err := b.refuseWhileCopiesRemain(ctx, cfg, dropped, req.GiveUpKeys); err != nil {
			return err
		}
		cfg.ClearDeclaredRetainedCopyEncryption()
		return nil
	})
	if err != nil {
		return apicontract.EncryptionPolicy{}, err
	}
	return b.policyAnswer(ctx, cfg), nil
}

// SetBackupSetEncryption is PUT /backup-sets/{source}/{set}/encryption: this
// set's own mode (inherit, off or required) and, for required, its own
// provider. A whole replace, like the retention override.
func (b *BackupService) SetBackupSetEncryption(ctx context.Context, id string, o apicontract.EncryptionOverride) (apicontract.EncryptionSetPolicy, error) {
	ctx, end := keycustody.WithResolutionSession(ctx)
	defer end()
	var kept, named *secretref.Ref
	return b.writeBackupSetEncryption(id, func(cfg *config.Config, bs *config.BackupSet) error {
		next := configProvider(o.KeyProvider)
		if o.KeepPrevious {
			old, _ := bs.DeclaredRetainedCopyEncryption()
			if old.KeyProvider == nil || old.KeyProvider.External == nil || next == nil {
				return fmt.Errorf("%w: keep_previous keeps the external reference a new key_provider replaces, and this set's own provider is not one", ErrInvalidRequest)
			}
			blk, _ := cfg.DeclaredRetainedCopyEncryption()
			blk.PreviousExternalKeys = keepReference(blk.PreviousExternalKeys, *old.KeyProvider.External)
			cfg.SetDeclaredRetainedCopyEncryption(blk)
			kept = referenceOf(*old.KeyProvider.External)
		}
		if next != nil && next.External != nil {
			named = referenceOf(*next.External)
		}
		bs.SetDeclaredRetainedCopyEncryption(config.RetainedCopyEncryptionOverride{Mode: o.Mode, KeyProvider: next})
		return nil
	}, func() { b.resolveReferences(ctx, kept, named) })
}

func referenceOf(s config.SecretSource) *secretref.Ref {
	return &secretref.Ref{File: s.File, Env: s.Env, Command: append([]string(nil), s.Command...)}
}

func (b *BackupService) resolveReferences(ctx context.Context, refs ...*secretref.Ref) {
	if b.keys == nil {
		return
	}
	for _, ref := range refs {
		if ref == nil {
			continue
		}
		if store, err := b.keys.Store(ctx); err == nil {
			_, _ = store.ExternalKeyID(ctx, *ref)
		}
	}
}

func sameReference(a, b config.SecretSource) bool {
	return a.File == b.File && a.Env == b.Env && slices.Equal(a.Command, b.Command)
}

func keepReference(kept []config.SecretSource, ref config.SecretSource) []config.SecretSource {
	for _, k := range kept {
		if sameReference(k, ref) {
			return kept
		}
	}
	return append(kept, config.SecretSource{File: ref.File, Env: ref.Env, Command: append([]string(nil), ref.Command...)})
}

func dropReference(kept []config.SecretSource, ref config.SecretSource) []config.SecretSource {
	out := kept[:0:0]
	for _, k := range kept {
		if !sameReference(k, ref) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (b *BackupService) forgetPrevious(ctx context.Context, cfg *config.Config, kept []config.SecretSource, f apicontract.EncryptionForgetPrevious) ([]config.SecretSource, error) {
	if f.Index < 0 || f.Index >= len(kept) {
		return nil, fmt.Errorf("%w: there is no kept reference at index %d (%d are kept)", ErrInvalidRequest, f.Index, len(kept))
	}
	entry := kept[f.Index]
	ref := secretref.Ref{File: entry.File, Env: entry.Env, Command: entry.Command}
	if ref.String() != f.Source {
		return nil, fmt.Errorf("%w: the kept reference at index %d is %s, not %s; read the policy again", ErrInvalidRequest, f.Index, ref, f.Source)
	}
	if err := b.refuseWhileCopiesRemain(ctx, cfg, []config.SecretSource{entry}, f.GiveUpKeys); err != nil {
		return nil, err
	}
	out := append(kept[:f.Index:f.Index], kept[f.Index+1:]...)
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (b *BackupService) refuseWhileCopiesRemain(ctx context.Context, cfg *config.Config, dropped []config.SecretSource, giveUp []string) error {
	if len(dropped) == 0 {
		return nil
	}
	store, err := b.keys.Store(ctx)
	if err != nil {
		return fmt.Errorf("service: opening key custody to count the copies the references open, so nothing was forgotten: %w", err)
	}
	blocking := map[string][]model.CopyRef{}
	cameBack := map[string]bool{}
	var unresolved []secretref.Ref
	for _, entry := range dropped {
		ref := secretref.Ref{File: entry.File, Env: entry.Env, Command: entry.Command}
		var wasDown bool
		if last, ok := store.LastExternalKeyID(ref); ok {
			reason, _, checked := store.LastExternalCheck(last)
			wasDown = checked && reason != ""
		}
		id, err := store.ExternalKeyID(ctx, ref)
		if err != nil {
			unresolved = append(unresolved, ref)
			continue
		}
		copies, err := b.journal.ActivePlacementsRecordingKey(ctx, id)
		if err != nil {
			return fmt.Errorf("service: counting the copies that record key %s: %w", id, err)
		}
		if len(copies) > 0 {
			blocking[id] = copies
			cameBack[id] = wasDown
		}
	}
	{
		reachable := map[string]bool{}
		blk, _ := cfg.DeclaredRetainedCopyEncryption()
		var configured []secretref.Ref
		if blk.KeyProvider != nil {
			configured = append(configured, blk.KeyProvider.ExternalRef())
		}
		for _, entry := range blk.PreviousExternalKeys {
			configured = append(configured, secretref.Ref{File: entry.File, Env: entry.Env, Command: entry.Command})
		}
		for _, src := range cfg.Sources {
			for _, bs := range src.BackupSets {
				if o, declared := bs.DeclaredRetainedCopyEncryption(); declared && o.KeyProvider != nil {
					configured = append(configured, o.KeyProvider.ExternalRef())
				}
			}
		}
		for _, ref := range configured {
			if id, err := store.ExternalKeyID(ctx, ref); err == nil {
				reachable[id] = true
			}
		}
		keys, err := store.Keys(ctx)
		if err != nil {
			return fmt.Errorf("service: listing the keys to count the copies the references open: %w", err)
		}
		for _, k := range keys {
			if k.Provider != keycustody.ProviderExternal || reachable[k.ID] {
				continue
			}
			copies, err := b.journal.ActivePlacementsRecordingKey(ctx, k.ID)
			if err != nil {
				return fmt.Errorf("service: counting the copies that record key %s: %w", k.ID, err)
			}
			if len(copies) > 0 {
				blocking[k.ID] = copies
			}
		}
	}
	var ids []string
	for id := range blocking {
		if !slices.Contains(giveUp, id) || cameBack[id] {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	var lines []string
	for _, id := range ids {
		var names []string
		for i, c := range blocking[id] {
			if i == 5 {
				names = append(names, fmt.Sprintf("and %d more", len(blocking[id])-5))
				break
			}
			names = append(names, c.String())
		}
		lines = append(lines, fmt.Sprintf("key %s, %d ACTIVE copies: %s", id, len(blocking[id]), strings.Join(names, ", ")))
	}
	why := "a reference still opens them"
	for _, id := range ids {
		if _, resolvedByDropped := cameBack[id]; !resolvedByDropped {
			why = "no reference that resolves opens them any more (a file may now hold another key)"
			break
		}
	}
	if len(unresolved) > 0 {
		why = fmt.Sprintf("%s does not resolve, so what it opens cannot be counted, and no reference that resolves opens them", unresolved[0])
	}
	for _, id := range ids {
		if cameBack[id] && slices.Contains(giveUp, id) {
			why = fmt.Sprintf("key %s was unreachable when you were asked and its reference opens it again now, so it was not given up; if you still want to give those copies up, repeat the command", id)
			break
		}
	}
	return fmt.Errorf("%w: %s; %s. Move them first with `retnd encryption reencrypt --key %s --dry-run`, or give them up for good (they will not open again) by repeating with --give-up-copies-of %s",
		placement.ErrKeyInUse, strings.Join(lines, "; "), why, ids[0], strings.Join(ids, ","))
}

// ClearBackupSetEncryption is DELETE /backup-sets/{source}/{set}/encryption:
// the set follows the deployment's policy again.
func (b *BackupService) ClearBackupSetEncryption(_ context.Context, id string) (apicontract.EncryptionSetPolicy, error) {
	return b.writeBackupSetEncryption(id, func(_ *config.Config, bs *config.BackupSet) error {
		bs.ClearDeclaredRetainedCopyEncryption()
		return nil
	}, nil)
}

func (b *BackupService) writeBackupSetEncryption(id string, mutate func(*config.Config, *config.BackupSet) error, written func()) (apicontract.EncryptionSetPolicy, error) {
	sourceName, setName, ok := splitBackupSetID(id)
	if !ok {
		return apicontract.EncryptionSetPolicy{}, fmt.Errorf("%w: %s", ErrBackupSetNotFound, id)
	}
	cfg, err := b.writeEncryptionConfig(func(cfg *config.Config) error {
		found := false
		for i := range cfg.Sources {
			if cfg.Sources[i].Name != sourceName {
				continue
			}
			for j := range cfg.Sources[i].BackupSets {
				if cfg.Sources[i].BackupSets[j].Name == setName {
					if err := mutate(cfg, &cfg.Sources[i].BackupSets[j]); err != nil {
						return err
					}
					found = true
				}
			}
		}
		if !found {
			return fmt.Errorf("%w: %s", ErrBackupSetNotFound, id)
		}
		return nil
	})
	if err != nil {
		return apicontract.EncryptionSetPolicy{}, err
	}
	if written != nil {
		written()
	}
	bs, _ := lookupBackupSet(cfg, sourceName, setName)
	return setPolicyOf(sourceName, bs, b.keys.lastExternalKeyID), nil
}

// writeEncryptionConfig is the recipe writeBackupSetRetention uses: re-read
// the file, apply the change, encode BEFORE validating (so the resolved
// fields never reach the file), validate with the boot-time rules, write
// atomically, adopt. It returns the validated config the engine now holds.
func (b *BackupService) writeEncryptionConfig(mutate func(*config.Config) error) (*config.Config, error) {
	if b.configPath == "" {
		return nil, ErrConfigNotFileBacked
	}
	b.configMu.Lock()
	defer b.configMu.Unlock()

	cfg, err := config.Load(b.configPath)
	if err != nil {
		return nil, fmt.Errorf("service: re-reading configuration: %w", err)
	}
	if err := mutate(cfg); err != nil {
		return nil, err
	}
	encoded, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("service: encoding configuration: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	applyValidators, err := planValidatorCatalog(cfg)
	if err != nil {
		return nil, err
	}
	if err := b.refuseMovedRepositoryLocations(context.Background(), cfg); err != nil {
		return nil, err
	}
	if err := writeConfigBytesAtomically(b.configPath, encoded); err != nil {
		return nil, fmt.Errorf("service: persisting configuration: %w", err)
	}
	applyValidators()
	b.adoptConfig(cfg)
	return cfg, nil
}

// bundleConfirmations maps key id to the newest confirmation time.
func (b *BackupService) bundleConfirmations(ctx context.Context) (map[string]time.Time, error) {
	cs, err := b.keys.registry().Confirmations(ctx)
	if err != nil {
		return nil, fmt.Errorf("service: reading bundle confirmations: %w", err)
	}
	at := map[string]time.Time{}
	for _, c := range cs {
		if prev, ok := at[c.KeyID]; !ok || c.ConfirmedAt.After(prev) {
			at[c.KeyID] = c.ConfirmedAt
		}
	}
	return at, nil
}

func (b *BackupService) keyStatus(ctx context.Context, store *keycustody.Store, rec keycustody.KeyRecord, confirmed map[string]time.Time) (apicontract.EncryptionKeyStatus, error) {
	out := apicontract.EncryptionKeyStatus{
		ID:        rec.ID,
		Status:    string(rec.Status),
		CreatedAt: rec.Created.UTC().Format(time.RFC3339),
		Suite:     rec.SuiteID,
		Provider:  keycustody.ProviderManaged,
	}
	if rec.Provider == keycustody.ProviderExternal {
		out.Provider = keycustody.ProviderExternal
	}
	if out.Suite == "" {
		out.Suite = keycustody.AgeFormatID
	}
	if rec.Retired != nil {
		out.RetiredAt = rec.Retired.UTC().Format(time.RFC3339)
	}
	if at, ok := confirmed[rec.ID]; ok {
		out.BundleConfirmed = true
		out.BundleConfirmedAt = at.UTC().Format(time.RFC3339)
	}
	if rec.Provider == keycustody.ProviderExternal {
		reason, at, checked := b.keys.lastExternalCheck(rec.ID)
		switch {
		case !checked:
			out.Resolvability = "not_checked"
			out.Reason = "not resolved yet: no backup cycle or alert pass has used this key"
		case reason != "":
			out.Resolvability = keycustody.Unreachable.String()
			out.Reason = reason
			out.CheckedAt = at.UTC().Format(time.RFC3339)
		default:
			out.Resolvability = keycustody.Resolves.String()
			out.Resolvable = true
			out.CheckedAt = at.UTC().Format(time.RFC3339)
		}
	} else {
		probe := store.Probe(ctx, rec.ID)
		out.Resolvability = probe.State.String()
		out.Resolvable = probe.State == keycustody.Resolves
		out.Reason = probe.Reason
	}

	copies, err := b.journal.ActivePlacementsRecordingKey(ctx, rec.ID)
	if err != nil {
		return out, fmt.Errorf("service: counting the copies that record key %s: %w", rec.ID, err)
	}
	out.CopiesRecording = len(copies)
	exports, err := b.keys.registry().Exports(ctx, rec.ID)
	if err != nil {
		return out, fmt.Errorf("service: reading the bundle exports of key %s: %w", rec.ID, err)
	}
	var newest time.Time
	for _, e := range exports {
		if e.ExportedAt.After(newest) {
			newest = e.ExportedAt
		}
	}
	if !newest.IsZero() {
		out.BundleExportedAt = newest.UTC().Format(time.RFC3339)
	}
	return out, nil
}

// ListEncryptionKeys is GET /encryption/keys: id, status, timestamps,
// resolvability and bundle confirmation for every managed key. Never bytes,
// never a recipient or a fingerprint: those are functions of the key.
func (b *BackupService) ListEncryptionKeys(ctx context.Context) (apicontract.ListEncryptionKeysResponse, error) {
	out := apicontract.ListEncryptionKeysResponse{Keys: []apicontract.EncryptionKeyStatus{}}
	b.keys.recheckLocalReferences(ctx)
	recs, err := b.keys.Keys(ctx)
	if err != nil {
		return out, fmt.Errorf("service: reading the key registry: %w", err)
	}
	if len(recs) == 0 {
		return out, nil
	}
	store, err := b.keys.Store(ctx)
	if err != nil {
		return out, err
	}
	confirmed, err := b.bundleConfirmations(ctx)
	if err != nil {
		return out, err
	}
	for _, rec := range recs {
		st, err := b.keyStatus(ctx, store, rec, confirmed)
		if err != nil {
			return out, err
		}
		out.Keys = append(out.Keys, st)
	}
	return out, nil
}

func (b *BackupService) oneKeyStatus(ctx context.Context, store *keycustody.Store, id string) (apicontract.EncryptionKeyStatus, error) {
	recs, err := store.Keys(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	confirmed, err := b.bundleConfirmations(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	for _, rec := range recs {
		if rec.ID == id {
			return b.keyStatus(ctx, store, rec, confirmed)
		}
	}
	return apicontract.EncryptionKeyStatus{}, fmt.Errorf("%w: %s", keycustody.ErrUnknownKey, id)
}

// CreateEncryptionKey is POST /encryption/keys: the first managed key, under
// suite, or under the policy's pinned suite when suite is empty, or under the
// build's default when the policy pins none.
func (b *BackupService) CreateEncryptionKey(ctx context.Context, suite string) (_ apicontract.EncryptionKeyStatus, err error) {
	defer func() { err = classifyEncryption(err) }()
	store, err := b.keys.Store(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	if suite == "" {
		suite, _ = b.state.Load().inner.Config.RetainedCopyEncryption.PinnedSuite()
	}
	rec, err := store.CreateIn(ctx, now(), suite)
	b.logger.KeyCreated(ctx, rec.ID, resultOfErr(err))
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	return b.oneKeyStatus(ctx, store, rec.ID)
}

// RotateEncryptionKey is POST /encryption/keys/rotate: a new active key, the
// old one superseded. New copies use the new key; every old copy still
// decrypts through the id recorded against it. The new key is under suite,
// or under the policy's pinned suite when suite is empty, or in the active
// key's own suite when the policy pins none. Rotating into another suite
// supersedes the old suite's active key in the same durable write.
func (b *BackupService) RotateEncryptionKey(ctx context.Context, suite string) (_ apicontract.EncryptionKeyStatus, err error) {
	defer func() { err = classifyEncryption(err) }()
	store, err := b.keys.Store(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	if suite == "" {
		suite, _ = b.state.Load().inner.Config.RetainedCopyEncryption.PinnedSuite()
	}
	previous, _, _ := b.keys.Active(ctx)
	rec, err := store.RotateTo(ctx, now(), suite)
	b.logger.KeyRotated(ctx, previous.ID, rec.ID, resultOfErr(err))
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	return b.oneKeyStatus(ctx, store, rec.ID)
}

// RetireEncryptionKey is POST /encryption/keys/{id}/retire. It is
// placement.RetireKey over the journal, which refuses naming the copies while
// an ACTIVE copy still records the key.
func (b *BackupService) RetireEncryptionKey(ctx context.Context, id string) (_ apicontract.EncryptionKeyStatus, err error) {
	defer func() { err = classifyEncryption(err) }()
	if err := placement.RetireKey(ctx, b.journal, b.logger, id, now()); err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	store, err := b.keys.Store(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	return b.oneKeyStatus(ctx, store, id)
}

func (b *BackupService) SupersedeEncryptionKey(ctx context.Context, id string) (_ apicontract.EncryptionKeyStatus, err error) {
	defer func() { err = classifyEncryption(err) }()
	ctx, end := keycustody.WithResolutionSession(ctx)
	defer end()
	store, err := b.keys.Store(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	cfg := b.state.Load().inner.Config
	writers := []keycustody.Writer{{
		Name: "the deployment's key provider",
		Ref:  cfg.RetainedCopyEncryption.KeyProvider.ExternalRef(),
		Fix:  "`" + cliecho.Binary + " encryption policy patch --external-file NEW --keep-previous`",
	}}
	for _, src := range cfg.Sources {
		for _, bs := range src.BackupSets {
			o, declared := bs.DeclaredRetainedCopyEncryption()
			if !declared || o.KeyProvider == nil || o.KeyProvider.External == nil {
				continue
			}
			set := src.Name + "/" + bs.Name
			writers = append(writers, keycustody.Writer{
				Name: "backup set " + set + "'s key provider",
				Ref:  o.KeyProvider.ExternalRef(),
				Fix:  "`" + cliecho.Binary + " encryption backup-set " + set + " --mode required --external-file NEW --keep-previous`",
			})
		}
	}
	_, changed, err := store.SupersedeExternal(ctx, id, writers)
	if err != nil || changed {
		b.logger.KeySuperseded(ctx, id, resultOfErr(err))
	}
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	return b.oneKeyStatus(ctx, store, id)
}

// ExportRecoveryBundle writes the disaster-recovery bundle for key id to w
// and records the export. It is the one operation in this file that lets key
// material leave the deployment, it needs a deliberate call, and what it
// returns is the receipt (id, digest, time), not the bundle.
func (b *BackupService) ExportRecoveryBundle(ctx context.Context, id string, w io.Writer) (_ apicontract.RecoveryBundleReceipt, err error) {
	defer func() { err = classifyEncryption(err) }()
	store, err := b.keys.Store(ctx)
	if err != nil {
		return apicontract.RecoveryBundleReceipt{}, err
	}
	r, err := store.Export(ctx, id, w, now())
	b.logger.KeyBundleExported(ctx, id, r.Digest, resultOfErr(err))
	if err != nil {
		return apicontract.RecoveryBundleReceipt{}, err
	}
	return apicontract.RecoveryBundleReceipt{KeyID: r.KeyID, Digest: r.Digest, ExportedAt: r.ExportedAt.UTC().Format(time.RFC3339)}, nil
}

// ExportRecoveryBundleBytes is ExportRecoveryBundle into memory, for the
// route that answers with the file. The caller is responsible for the bytes
// (no-store headers, zeroing).
func (b *BackupService) ExportRecoveryBundleBytes(ctx context.Context, id string) ([]byte, error) {
	var buf bytes.Buffer
	if _, err := b.ExportRecoveryBundle(ctx, id, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ImportRecoveryBundle registers the key a recovery bundle carries, read from
// r, in this deployment (`retnd encryption key import`). It is the other end
// of ExportRecoveryBundle and it is host-local on purpose: it has no route,
// because the bundle is key material and a request body is a place material
// does not belong. What it returns is the key's status, never the bundle.
// imported is false when the key was already held, byte for byte.
func (b *BackupService) ImportRecoveryBundle(ctx context.Context, r io.Reader) (_ apicontract.EncryptionKeyStatus, imported bool, err error) {
	defer func() { err = classifyEncryption(err) }()
	bundle, err := keycustody.ReadBundle(r)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, false, err
	}
	store, err := b.keys.Store(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, false, err
	}
	rec, imported, err := store.Import(ctx, bundle, now())
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, false, err
	}
	status, err := b.oneKeyStatus(ctx, store, rec.ID)
	return status, imported, err
}

// ConfirmRecoveryBundle is POST /encryption/keys/{id}/confirm. A statement,
// not an upload: with no digest it confirms the newest export recorded for
// the key, with one it must match an export. It clears the durable degraded
// state (health.Report.KeyCustody) and is refused when nothing was exported.
func (b *BackupService) ConfirmRecoveryBundle(ctx context.Context, id, digest string) (_ apicontract.EncryptionKeyStatus, err error) {
	defer func() { err = classifyEncryption(err) }()
	store, err := b.keys.Store(ctx)
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	if _, err := b.oneKeyStatus(ctx, store, id); err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	if digest == "" {
		exports, err := b.keys.registry().Exports(ctx, id)
		if err != nil {
			return apicontract.EncryptionKeyStatus{}, err
		}
		if len(exports) == 0 {
			b.logger.KeyBundleConfirmed(ctx, id, resultOfErr(keycustody.ErrNoSuchExport))
			return apicontract.EncryptionKeyStatus{}, fmt.Errorf("%w: key %s has no exported bundle to confirm", keycustody.ErrNoSuchExport, id)
		}
		newest := exports[0]
		for _, e := range exports {
			if e.ExportedAt.After(newest.ExportedAt) {
				newest = e
			}
		}
		digest = newest.Digest
	}
	err = store.Confirm(ctx, id, digest, now())
	b.logger.KeyBundleConfirmed(ctx, id, resultOfErr(err))
	if err != nil {
		return apicontract.EncryptionKeyStatus{}, err
	}
	return b.oneKeyStatus(ctx, store, id)
}

// TestEncryptionProvider is POST /encryption/providers/test: whether the
// named provider resolves right now, and why not. The reference is read from
// the request and answered as its description. The material is discarded as
// soon as it is known to exist.
func (b *BackupService) TestEncryptionProvider(ctx context.Context, req apicontract.EncryptionProviderTestRequest) (_ apicontract.EncryptionProviderProbe, err error) {
	defer func() { err = classifyEncryption(err) }()
	var p keycustody.Provider
	if req.ManagedKeyID != "" {
		p.Managed = req.ManagedKeyID
	}
	if req.External != nil {
		p.External = secretref.Ref{File: req.External.File, Env: req.External.Env, Command: append([]string(nil), req.External.Command...)}
		if err := p.External.Validate(); err != nil {
			return apicontract.EncryptionProviderProbe{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
		}
	}
	if p.Managed == "" && p.External.IsZero() {
		return apicontract.EncryptionProviderProbe{}, fmt.Errorf("%w: name a managed key id or an external reference to test", ErrInvalidRequest)
	}
	var probe keycustody.Probe
	if p.Managed != "" && p.External.IsZero() {
		store, err := b.keys.Store(ctx)
		if err != nil {
			return apicontract.EncryptionProviderProbe{}, err
		}
		probe = store.Probe(ctx, p.Managed)
	} else if p.Managed == "" {
		probe = keycustody.DiagnoseExternal(ctx, p.External)
	} else {
		store, err := b.keys.Store(ctx)
		if err != nil {
			return apicontract.EncryptionProviderProbe{}, err
		}
		probe = store.Resolvability(ctx, p)
	}
	return apicontract.EncryptionProviderProbe{Source: probe.Source, State: probe.State.String(), Reason: probe.Reason}, nil
}

// EncryptionCopies is GET /encryption/copies?artifact=: for each copy of one
// backup, whether it is encrypted, under which key and format, and whether
// that key resolves. A plaintext copy says Encrypted false and nothing else.
func (b *BackupService) EncryptionCopies(ctx context.Context, artifactID string) (apicontract.ListEncryptionCopiesResponse, error) {
	ctx, end := keycustody.WithResolutionSession(ctx)
	defer end()
	a, err := b.GetArtifact(ctx, artifactID)
	if err != nil {
		return apicontract.ListEncryptionCopiesResponse{}, err
	}
	id, err := app.ParseArtifactID(artifactID)
	if err != nil {
		return apicontract.ListEncryptionCopiesResponse{}, fmt.Errorf("%w: %s", ErrArtifactNotFound, artifactID)
	}
	out := apicontract.ListEncryptionCopiesResponse{ArtifactID: a.ID, Copies: []apicontract.EncryptionCopy{}}
	for _, p := range a.Placements {
		c := apicontract.EncryptionCopy{Medium: p.Medium}
		enc, ok, err := b.journal.PlacementEncryption(ctx, id, p.Medium)
		if err != nil {
			return out, fmt.Errorf("service: reading the encryption of %s on %s: %w", artifactID, p.Medium, err)
		}
		if ok {
			c.Encrypted = true
			c.Format = enc.FormatID
			c.FormatVersion = enc.FormatVersion
			c.KeyID = enc.KeyID
			c.StoredSize = enc.StoredSize
			c.StoredDigestAlgorithm = enc.StoredHashAlg
			c.StoredDigest = enc.StoredHash
			c.PlaintextDigest = a.Checksum
			resolvable := b.keyResolves(ctx, enc.KeyID)
			c.KeyResolvable = &resolvable
		}
		out.Copies = append(out.Copies, c)
	}
	return out, nil
}

func (b *BackupService) keyResolves(ctx context.Context, keyID string) bool {
	store, err := b.keys.Store(ctx)
	if err != nil {
		return false
	}
	return store.Probe(ctx, keyID).State == keycustody.Resolves
}

// prepareDecryptVerify is every refusal a decrypt-verify has, in the order it
// has them and before anything is read: a bad id, a set that cannot be
// scrubbed, a backup with no encrypted copy, and a copy whose recorded key
// does not resolve (ErrEncryptionKeyUnresolvable). The route, the engine's
// background start and the terminal's own run all come through here, which is
// why the refusal reads the same on each.
func (b *BackupService) prepareDecryptVerify(ctx context.Context, req apicontract.StartDecryptVerifyRequest) (model.BackupSetID, model.ArtifactID, error) {
	id, err := app.ParseArtifactID(req.ArtifactID)
	if err != nil {
		return model.BackupSetID{}, model.ArtifactID{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	set, err := b.assuranceSet(id.Set.String())
	if err != nil {
		return model.BackupSetID{}, model.ArtifactID{}, err
	}
	a, err := b.GetArtifact(ctx, req.ArtifactID)
	if err != nil {
		return model.BackupSetID{}, model.ArtifactID{}, err
	}
	var encrypted int
	for _, p := range a.Placements {
		if req.Medium != "" && p.Medium != req.Medium {
			continue
		}
		enc, ok, err := b.journal.PlacementEncryption(ctx, id, p.Medium)
		if err != nil {
			return model.BackupSetID{}, model.ArtifactID{}, fmt.Errorf("service: reading the encryption of %s on %s: %w", req.ArtifactID, p.Medium, err)
		}
		if !ok {
			continue
		}
		encrypted++
		if !b.keyResolves(ctx, enc.KeyID) {
			return model.BackupSetID{}, model.ArtifactID{}, fmt.Errorf("%w: %s on %s was written under key %s", ErrEncryptionKeyUnresolvable, req.ArtifactID, p.Medium, enc.KeyID)
		}
	}
	if encrypted == 0 {
		return model.BackupSetID{}, model.ArtifactID{}, fmt.Errorf("%w: %s has no encrypted copy to decrypt-verify", ErrInvalidRequest, req.ArtifactID)
	}
	return set, id, nil
}

func decryptVerifyScrub(id model.ArtifactID, req apicontract.StartDecryptVerifyRequest, opID string) app.ScrubRequest {
	return app.ScrubRequest{
		Trigger: state.ScrubByManual, Artifact: &id, Medium: req.Medium,
		Content: true, AllowEgress: req.AcknowledgeEgress, OpID: opID,
	}
}

// RunDecryptVerify is the terminal's decrypt-verify when no engine is
// serving: the same refusals, then the same content scrub, run to the end in
// this process, with ctx as the only way to stop it.
func (b *BackupService) RunDecryptVerify(ctx context.Context, req apicontract.StartDecryptVerifyRequest) (apicontract.ScrubResult, error) {
	_, id, err := b.prepareDecryptVerify(ctx, req)
	if err != nil {
		return apicontract.ScrubResult{}, err
	}
	sum, err := b.state.Load().inner.Scrub(app.WithBackupSetHolds(ctx, b.holds), decryptVerifyScrub(id, req, ""))
	if err != nil {
		return apicontract.ScrubResult{}, err
	}
	return sum.Wire(), nil
}

// StartDecryptVerify is POST /encryption/verify: a content scrub of one
// backup's copy on a medium, which for an encrypted copy is a streaming
// decrypt whose plaintext digest has to equal the recorded one. It starts
// under the same operation registry as a scrub, so the cancel route is the
// same route from a terminal and from a browser (N1.20).
//
// Without the egress acknowledgement the scrub refuses a read the medium
// would bill for, which is the existing refusal and not a second one.
func (b *BackupService) StartDecryptVerify(ctx context.Context, req apicontract.StartDecryptVerifyRequest) (ScrubStarted, error) {
	set, id, err := b.prepareDecryptVerify(ctx, req)
	if err != nil {
		return ScrubStarted{}, err
	}
	opID := uuid.NewString()
	opCtx, cancel := context.WithCancelCause(b.ctx)
	b.ops.mu.Lock()
	if b.ops.running(opKindScrub, set.String()) != nil {
		b.ops.mu.Unlock()
		cancel(nil)
		return ScrubStarted{}, ErrScrubRunning
	}
	op := &assuranceOp{id: opID, kind: opKindScrub, set: set.String(), cancel: cancel}
	b.ops.add(op)
	b.ops.mu.Unlock()
	// The decrypt counts the plaintext it has read into the operation, so the
	// record can say how far along a running verify is (#1303).
	opCtx = placement.WithReadProgress(opCtx, op.addBytesRead)

	inner := b.state.Load().inner
	scrub := decryptVerifyScrub(id, req, opID)
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		defer b.ops.finish(opID)
		defer func() {
			if r := recover(); r != nil {
				b.logger.Error(context.Background(), "decrypt-verify-panic", fmt.Errorf("recovered panic: %v", r))
			}
		}()
		if _, err := inner.Scrub(app.WithBackupSetHolds(opCtx, b.holds), scrub); err != nil && opCtx.Err() == nil {
			b.logger.Error(context.Background(), "decrypt-verify", err)
		}
	}()
	return ScrubStarted{BackupSetID: set.String(), OperationID: opID}, nil
}

// resultOfErr is the obs Result an event for err carries.
func resultOfErr(err error) obs.Result {
	if err != nil {
		return obs.ResultError
	}
	return obs.ResultSuccess
}

// annotateEncryption fills each placement's encryption state so the Backups
// list can show a column without a request per row. It reads one record per
// placement on a medium (the local copy is never encrypted) and probes each
// distinct key once per call. A read that fails leaves the copy unannotated
// rather than failing a list that is not about encryption.
func (b *BackupService) annotateEncryption(ctx context.Context, arts []Artifact) {
	resolves := map[string]bool{}
	for i := range arts {
		id, err := app.ParseArtifactID(arts[i].ID)
		if err != nil {
			continue
		}
		for j := range arts[i].Placements {
			p := &arts[i].Placements[j]
			if p.Medium == state.MediumLocal {
				continue
			}
			enc, ok, err := b.journal.PlacementEncryption(ctx, id, p.Medium)
			if err != nil || !ok {
				continue
			}
			r, seen := resolves[enc.KeyID]
			if !seen {
				r = b.keyResolves(ctx, enc.KeyID)
				resolves[enc.KeyID] = r
			}
			p.Encrypted, p.EncryptionKeyID, p.EncryptionKeyResolvable = true, enc.KeyID, &r
			p.EncryptionSuite = enc.FormatID
		}
	}
}
