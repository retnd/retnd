/**
 * The Retained-copy encryption card on Settings (EPIC N, issue #995; design
 * docs/design/994-retained-copy-encryption.html, sections 2, 3, 6 and 7).
 *
 * # Off is one switch and one sentence
 *
 * The default card says what Off is (today's bytes, today's rows) and offers
 * the switch. There is no format, cipher, chunk-size, nonce or KDF field, in
 * either state. What the build uses is drawn once as a deployment-wide
 * readout, so the absence of a knob is visible.
 *
 * # On is a status card
 *
 * The active managed key by id, when it was created, its status, whether a
 * recovery bundle is confirmed, and the notice that nags durably until one
 * is. There is no Show key, Copy key or Reveal, and no field that could hold
 * one: a key here is an id, a status and two timestamps.
 *
 * # The suite (EPIC T, #1318)
 *
 * With encryption on, the card lists the registry's suites (SuiteControls.tsx)
 * and the choice is the one format decision there is: a suite is a library's
 * construction with its own Describe() sentence, not a cipher or a chunk
 * size. Changing it walks patch, rotate, bundle and confirm, and a policy
 * whose suite has no active key says so here, as the engine refuses copies
 * under it.
 *
 * # Every write goes through the route
 *
 * Enable, turn off, reset and the external reference are PATCH
 * /encryption/policy (or reset), so Validate and the hot reload run, and the
 * card then RE-READS the policy: what it shows is what the engine now
 * resolves, never what it hoped it wrote. A write nothing re-resolves would be
 * the retention-override silent no-op under a new name.
 *
 * # The recovery bundle
 *
 * Export is a download and nothing is rendered. exportRecoveryBundle (the
 * client) saves the file and hands back a receipt (key id, digest, file name);
 * the material is never in this component's state, a store or a cache.
 * Confirming is a separate act and a statement, never an upload: the bundle's
 * digest is not asked for, and the card accepts no key bytes anywhere.
 */
import { useId, useState } from "react";
import { useMounted } from "@shared/hooks/useMounted";
import { useApi } from "@shared/api/ApiContext";
import { describeFailure, isNotConfigured } from "@shared/api/failure";
import { Banner } from "@shared/components/Banner";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { Cell, CellGrid } from "@shared/components/Definitions";
import { ErrorState } from "@shared/components/EmptyState";
import { FieldHelp } from "@shared/components/FieldHelp";
import { FIELD_HELP } from "@shared/components/fieldHelpCopy";
import { WarningBanner } from "@shared/components/WarningBanner";
import { useAsync } from "@shared/hooks/useAsync";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { EncryptionKey, EncryptionPolicy, KeptReference } from "@shared/types/encryption";
import { stamp } from "@shared/utilities/format";
import { BundleDialog } from "./BundleDialog";
import { clipText } from "./ClippedText";
import { EncryptionChip } from "./EncryptionChips";
import { EMPTY_REFERENCE, ExternalReferenceFields, referenceOf } from "./ExternalReferenceFields";
import type { ReferenceDraft } from "./ExternalReferenceFields";
import {
  keyCreateCommand, keyRetireCommand, keyRotateCommand, policyPatchCommand, policyResetCommand, reencryptCommand
} from "./encryptionCommands";
import { endSentence, suiteWithoutKey } from "./encryptionState";
import { ForgetDialog, GiveUpNotice, SupersedeDialog } from "./KeyLifecycleDialogs";
import { KeptReferences } from "./KeptReferences";
import { KeysTable } from "./KeysTable";
import { externalWriter, holderChip, holderOf, keysRemovedWithTheBlock, managedWriter, referenceUnresolved, supersedable, supersedeNote, keyUnresolvable, writtenKeys } from "./keyStates";
import { ReencryptDialog } from "./ReencryptDialog";
import { readKeys, readPolicy, readSuites } from "./offered";
import { SuiteChangeFlow, SuiteChoice } from "./SuiteControls";
import "./encryption.css";

type Dialog =
  | { kind: "enable" }
  | { kind: "external" }
  | { kind: "off" }
  | { kind: "reset" }
  | { kind: "rotate" }
  | { kind: "bundle"; key: EncryptionKey }
  | { kind: "retire"; key: EncryptionKey }
  | { kind: "supersede"; key: EncryptionKey }
  | { kind: "forget"; reference: KeptReference }
  | { kind: "reencrypt"; key: EncryptionKey }
  | { kind: "suite"; suite: string; start?: "patch" | "rotate" };

export function EncryptionCard({ readOnly }: { readOnly: boolean }) {
  const api = useApi();
  const policy = useAsync(() => readPolicy(api), [api]);
  const keys = useAsync(() => readKeys(api), [api]);
  // The registry (EPIC T, #1318). A server without it answers [], which draws
  // no Suite group; a failed read draws none either, since the policy and
  // keys above already say whether encryption works.
  const suites = useAsync(() => readSuites(api), [api]);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [busy, setBusy] = useState(false);
  const [resetAccepted, setResetAccepted] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const mountedRef = useMounted();
  const heading = (
    <InfoTooltip id="encryption.card">
      <h2 className="eyebrow">Retained-copy encryption</h2>
    </InfoTooltip>
  );

  const reload = () => { policy.reload(); keys.reload(); suites.reload(); };
  const close = () => {
    if (!mountedRef.current) return;
    setDialog(null);
    setFailure(null);
    setResetAccepted(false);
  };

  /** One mutation: busy while it runs, the engine's own words if it refuses,
   *  and a re-read of everything the card shows once it has landed. */
  const act = async (work: () => Promise<unknown>, fallback: string): Promise<boolean> => {
    setBusy(true);
    setFailure(null);
    try {
      await work();
      if (!mountedRef.current) return true;
      reload();
      return true;
    } catch (e) {
      if (!mountedRef.current) return false;
      setFailure(describeFailure(e, fallback).message);
      setResetAccepted(false);
      keys.reload();
      policy.reload();
      return false;
    } finally {
      if (mountedRef.current) setBusy(false);
    }
  };

  if (policy.error && (policy.error.code === "ENCRYPTION_UNAVAILABLE" || isNotConfigured(policy.error))) {
    return (
      <section className="card" data-encryption-card="" data-state="unavailable">
        <div className="card__header">{heading}</div>
        <div className="card__body">
          <Banner tone="info" dismissible={false}>
            <span style={{ fontSize: "var(--text-sm)" }}>
              {"This deployment has no configuration file to write the policy into, so retained-copy encryption cannot be set from here."}
            </span>
          </Banner>
        </div>
      </section>
    );
  }
  if (policy.error) {
    return (
      <section className="card" data-encryption-card="" data-state="error">
        <div className="card__header">{heading}</div>
        <div className="card__body">
          <ErrorState message={policy.error.message} remediation={policy.error.remediation} correlationId={policy.error.correlationId} onRetry={reload} />
        </div>
      </section>
    );
  }
  if (policy.data === null) {
    return (
      <section className="card" data-encryption-card="" data-state="loading">
        <div className="card__header">{heading}</div>
        <div className="card__body">
          <p style={{ margin: 0, fontSize: 13, color: "var(--text-2)" }}>Reading this deployment's encryption policy...</p>
        </div>
      </section>
    );
  }

  const p: EncryptionPolicy = policy.data;
  const on = p.mode === "required";
  const keyList = keys.data ?? [];
  const active = keyList.find((k) => k.status === "active" && k.provider !== "external") ?? null;
  const unconfirmed = keyList.filter((k) => k.status !== "retired" && k.provider !== "external" && !k.bundleConfirmed);
  const unresolvable = keyList.filter(keyUnresolvable);
  const kept = p.previousExternalKeys ?? [];
  const atStake = keysRemovedWithTheBlock(p, kept, keyList).map((k) => ({ id: k.id, copies: k.copiesRecording }));
  const resetGiveUp = resetAccepted ? atStake.map((k) => k.id) : [];
  const writer = externalWriter(p);
  const supersedeNotes = new Map(supersedable(keyList, kept, writer, writtenKeys(p)).map((k) => [k.id, supersedeNote(k, kept, writer)] as const));
  const owedSuite = suiteWithoutKey(p, keyList);
  const holder = holderOf(p, keyList);
  const holderState = holderChip(p, keyList);

  return (
    <section className="card" data-encryption-card="" data-state={on ? "on" : "off"}>
      <div
        className="card__header"
        style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12, flexWrap: "wrap" }}
      >
        {heading}
        {on && holderState ? <EncryptionChip state={holderState} /> : null}
      </div>
      <div className="card__body" style={{ display: "flex", flexDirection: "column", gap: 14 }}>
        <InfoTooltip id="encryption.enable" block>
          <label style={{ display: "inline-flex", gap: 10, alignItems: "center", fontSize: "var(--text-sm)", fontWeight: 600 }}>
            <input
              type="checkbox"
              role="switch"
              aria-label="Encrypt copies sent to destinations"
              checked={on}
              disabled={readOnly || busy}
              onChange={() => setDialog(on ? { kind: "off" } : { kind: "enable" })}
            />
            Encrypt copies sent to destinations
          </label>
        </InfoTooltip>

        {!on ? (
          <p style={{ margin: 0, fontSize: 13, color: "var(--text-2)", maxWidth: "78ch" }}>
            Off. Copies are written exactly as they are today: the same bytes, the same catalog rows, the same
            verification classes. The local copy is never encrypted; this applies to copies sent to a destination.
          </p>
        ) : (
          <>
            <CellGrid min={220}>
              <Cell label="Key holder" value={p.keyProvider.kind === "managed" ? "This deployment, in a folder beside config.yaml" : p.keyProvider.kind === "external" ? p.keyProvider.source ?? "An external reference" : "None"} />
              {holder ? <Cell label="Key" value={holder.resolved ? holder.id : holder.id + " (not resolved yet)"} mono /> : null}
              {holder ? <Cell label="Created" value={holder.key ? stamp(holder.key.createdAt) : "no copy written under it yet"} /> : null}
              {active && p.keyProvider.kind === "managed" ? (
                <Cell
                  label="Recovery bundle"
                  value={active.bundleConfirmed ? "confirmed" + (active.bundleConfirmedAt ? " " + stamp(active.bundleConfirmedAt) : "") : active.bundleExportedAt ? "exported " + stamp(active.bundleExportedAt) + ", not yet confirmed" : "not confirmed"}
                />
              ) : null}
            </CellGrid>

            <KeptReferences
              kept={kept}
              keys={keyList}
              readOnly={readOnly}
              busy={busy}
              onForget={(reference) => { setFailure(null); setDialog({ kind: "forget", reference }); }}
            />

            <SuiteChoice
              suites={suites.data ?? []}
              current={p.suite ?? null}
              configured={p.suiteConfigured ?? null}
              disabled={readOnly || busy}
              onChoose={(id) => setDialog({ kind: "suite", suite: id })}
            />

            {owedSuite ? (
              <WarningBanner
                tone="danger"
                eyebrow="Suite"
                title={"No active key for suite " + clipText(owedSuite)}
                tip="encryption.health.suite"
                dismissible={false}
                actions={
                  readOnly ? null : (
                    <InfoTooltip id="encryption.key.rotate">
                      <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={() => setDialog({ kind: "suite", suite: owedSuite, start: "rotate" })}>
                        Rotate key
                      </button>
                    </InfoTooltip>
                  )
                }
              >
                {"The policy names " + clipText(owedSuite) + " and no active key belongs to it, so copies under the policy are refused, before anything is deleted at the source or on a medium, until a key is rotated under it. Nothing is written under another suite."}
              </WarningBanner>
            ) : null}

            {unconfirmed.map((k) => (
              <WarningBanner
                key={"bundle-" + k.id}
                tone="warn"
                eyebrow="Recovery bundle"
                title={k.bundleExportedAt ? "Bundle exported, not yet confirmed" : "No confirmed recovery bundle"}
                tip="encryption.health.bundle"
                dismissible={false}
                actions={
                  readOnly ? null : (
                    <span style={{ display: "inline-flex", gap: 8, flexWrap: "wrap" }}>
                      <InfoTooltip id="encryption.bundle.export">
                        <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={() => setDialog({ kind: "bundle", key: k })}>
                          Export recovery bundle
                        </button>
                      </InfoTooltip>
                      <InfoTooltip id="encryption.bundle.confirm">
                        <button
                          type="button"
                          className="btn btn--sm btn--strong-edge"
                          disabled={busy}
                          onClick={() => void act(() => api.confirmRecoveryBundle(k.id), "the bundle was not confirmed")}
                        >
                          I have stored the bundle safely
                        </button>
                      </InfoTooltip>
                    </span>
                  )
                }
              >
                {"Copies are being encrypted under key " + k.id + ", which exists only on this host. If this host is lost, so are they. " +
                  (k.bundleExportedAt
                    ? "A bundle was exported " + stamp(k.bundleExportedAt) + ". A download can land on this same host, which moves nothing: confirm once the file is somewhere this machine's loss would not take with it."
                    : "Export the bundle, store it away from this machine, then confirm here.") +
                  " This stays until you do, including across restarts."}
              </WarningBanner>
            ))}

            {unresolvable.map((k) => (
              <WarningBanner
                key={"missing-" + k.id}
                tone="danger"
                eyebrow="Key"
                title={"A required key cannot be resolved: " + k.id}
                tip="encryption.health.keyMissing"
                dismissible={false}
              >
                {endSentence(k.reason ?? "The key does not resolve right now.") + " Copies that need it are refused rather than written in plaintext, and nothing was deleted."}
              </WarningBanner>
            ))}

            {failure && dialog === null ? <Banner tone="danger" dismissKey={failure}><span style={{ fontSize: "var(--text-sm)" }}>{failure}</span></Banner> : null}

            {readOnly ? null : (
              <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                {active ? (
                  <InfoTooltip id="encryption.bundle.export">
                    <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={() => setDialog({ kind: "bundle", key: active })}>
                      Export recovery bundle
                    </button>
                  </InfoTooltip>
                ) : null}
                <InfoTooltip id="encryption.key.rotate">
                  <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy || !active} onClick={() => setDialog({ kind: "rotate" })}>
                    Rotate key
                  </button>
                </InfoTooltip>
                <InfoTooltip id="encryption.keyProvider">
                  <button type="button" className="btn btn--sm btn--quiet" disabled={busy} onClick={() => setDialog({ kind: "external" })}>
                    Use an external key reference instead
                  </button>
                </InfoTooltip>
                <button type="button" className="btn btn--sm btn--quiet" disabled={busy} onClick={() => setDialog({ kind: "reset" })}>
                  Remove the policy block
                </button>
              </div>
            )}

            {keyList.length > 0 ? (
              <KeysTable
                keys={keyList}
                supersedeNotes={supersedeNotes}
                managedWritten={managedWriter(p) || !externalWriter(p)}
                readOnly={readOnly}
                busy={busy}
                onSupersede={(key) => { setFailure(null); setDialog({ kind: "supersede", key }); }}
                onReencrypt={(key) => { setFailure(null); setDialog({ kind: "reencrypt", key }); }}
                onRetire={(key) => { setFailure(null); setDialog({ kind: "retire", key }); }}
              />
            ) : null}
          </>
        )}

        <div className="ereadout" data-deployment-wide="">
          <span className="ereadout__lab">Deployment-wide</span>
          <span>
            {on && (suites.data ?? []).length > 0
              ? "Format: the suite above, recorded per copy. There is no cipher, chunk size or nonce to set: each suite is one library construction."
              : "Format: recorded per copy by the build. There is no cipher, chunk size or algorithm to choose."}
          </span>
        </div>

        <CommandEcho
          label="Equivalent command"
          commands={on ? [policyPatchCommand({ mode: "required" }), keyRotateCommand()] : [policyPatchCommand({ mode: "required", keyProvider: { managed: true } }), keyCreateCommand()]}
        />
      </div>

      {dialog?.kind === "enable" ? (
        <EnableDialog
          hasActiveKey={active !== null}
          busy={busy}
          failure={failure}
          onCancel={close}
          onEnable={(external) =>
            void act(async () => {
              if (external) {
                await api.patchEncryptionPolicy({ mode: "required", keyProvider: { external } });
              } else {
                // The key first, so a required policy never exists without one.
                if (active === null) await api.createEncryptionKey();
                await api.patchEncryptionPolicy({ mode: "required", keyProvider: { managed: true } });
              }
            }, "encryption was not enabled").then((ok) => ok && mountedRef.current && close())
          }
        />
      ) : null}

      {dialog?.kind === "external" ? (
        <ExternalDialog
          busy={busy}
          failure={failure}
          current={p.keyProvider.kind === "external" ? { source: p.keyProvider.source ?? "the current reference", copies: holder?.key?.copiesRecording ?? 0 } : null}
          onCancel={close}
          onSave={(external, keep) =>
            void act(() => api.patchEncryptionPolicy({ keyProvider: { external }, ...(keep ? { keepPrevious: true } : {}) }), "the reference was not saved").then(async (ok) => {
              if (!ok || !mountedRef.current) return;
              if (!keep) {
                close();
                return;
              }
              const offered = new Set(supersedeNotes.keys());
              const [nextPolicy, nextKeys] = await Promise.all([readPolicy(api), readKeys(api)]).catch(() => [null, null] as const);
              if (!mountedRef.current) return;
              const left = nextPolicy && nextKeys ? supersedable(nextKeys, nextPolicy.previousExternalKeys ?? [], externalWriter(nextPolicy), writtenKeys(nextPolicy)).find((k) => !offered.has(k.id)) : undefined;
              setFailure(null);
              setDialog(left ? { kind: "supersede", key: left } : null);
            })
          }
        />
      ) : null}

      <ConfirmationDialog
        open={dialog?.kind === "off"}
        eyebrow="Retained-copy encryption"
        title="Turn encryption off?"
        confirmLabel="Turn off"
        disabled={busy}
        onCancel={close}
        onConfirm={() => void act(() => api.patchEncryptionPolicy({ mode: "off" }), "encryption was not turned off").then((ok) => ok && mountedRef.current && close())}
      >
        <p style={{ margin: 0 }}>
          New copies sent to a destination are written as plaintext again. Copies already written stay encrypted and stay readable through the key recorded against each of them, so keep the recovery bundle.
        </p>
        <CommandEcho label="Equivalent command" commands={[policyPatchCommand({ mode: "off" })]} />
        {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
      </ConfirmationDialog>

      <ConfirmationDialog
        open={dialog?.kind === "reset"}
        eyebrow="Retained-copy encryption"
        title="Remove the encryption block?"
        confirmLabel={atStake.length > 0 ? "Give up the copies and remove the block" : "Remove the block"}
        disabled={busy || (atStake.length > 0 && !resetAccepted)}
        onCancel={close}
        onConfirm={() => void act(() => api.resetEncryptionPolicy({ giveUpKeys: resetGiveUp }), "the policy block was not removed").then((ok) => ok && mountedRef.current && close())}
      >
        <p style={{ margin: 0 }}>
          {atStake.length > 0
            ? "The deployment resolves to off with no key provider, and the references below are removed. Copies already written stay encrypted. Those under a managed key stay readable through it; those under the external keys below will not open again."
            : keyList.some((k) => k.provider === "external" && k.copiesRecording > 0 && k.resolvability !== "resolves")
              ? "The deployment resolves to off with no key provider. Copies already written stay encrypted; those under a key you gave up earlier stay unreadable, the rest stay readable through their recorded keys."
              : "The deployment resolves to off with no key provider. Copies already written stay encrypted and stay readable through their recorded keys."}
        </p>
        {atStake.length > 0 ? (
          <GiveUpNotice
            keys={atStake}
            intro="These external keys have ACTIVE copies, and removing the block removes the references that open them:"
            accepted={resetAccepted}
            onChange={setResetAccepted}
          />
        ) : null}
        <CommandEcho label="Equivalent command" commands={[policyResetCommand(resetGiveUp)]} />
        {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
      </ConfirmationDialog>

      <ConfirmationDialog
        open={dialog?.kind === "rotate"}
        eyebrow="Rotate key"
        title="Rotate the managed key?"
        confirmLabel="Rotate key"
        disabled={busy}
        onCancel={close}
        onConfirm={() => void act(() => api.rotateEncryptionKey(), "the key was not rotated").then((ok) => ok && mountedRef.current && close())}
      >
        <p style={{ margin: 0 }}>Rotating creates a new active key. From now on:</p>
        <ul style={{ margin: 0, paddingLeft: 18 }}>
          <li>New copies are encrypted under the new key.</li>
          <li>Every copy made so far stays readable through the key recorded against it.</li>
          <li>The current key becomes Superseded and stays readable while any copy records it.</li>
          <li>Nothing is re-encrypted.</li>
        </ul>
        <WarningBanner tone="warn" title="The new key will have no confirmed bundle." dismissible={false}>
          The notice here and on the Dashboard returns until you export and confirm a bundle for the new key.
        </WarningBanner>
        <CommandEcho label="Equivalent command" commands={[keyRotateCommand()]} />
        {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
      </ConfirmationDialog>

      {dialog?.kind === "retire" ? (
        <RetireDialog
          keyId={dialog.key.id}
          copies={dialog.key.copiesRecording}
          busy={busy}
          refusal={failure}
          onCancel={close}
          onReencrypt={() => { setFailure(null); setDialog({ kind: "reencrypt", key: dialog.key }); }}
          onRetire={() => void act(() => api.retireEncryptionKey(dialog.key.id), "the key was not retired").then((ok) => ok && mountedRef.current && close())}
        />
      ) : null}

      {dialog?.kind === "supersede" ? (
        <SupersedeDialog
          keyId={dialog.key.id}
          busy={busy}
          failure={failure}
          onCancel={close}
          onConfirm={() => void act(() => api.supersedeEncryptionKey(dialog.key.id), "the key was not superseded").then((ok) => ok && mountedRef.current && close())}
        />
      ) : null}

      {dialog?.kind === "forget" ? (
        <ForgetDialog
          reference={dialog.reference}
          stranded={referenceUnresolved(dialog.reference, keyList) ? keyList.filter((k) => k.provider === "external" && k.copiesRecording > 0 && k.resolvability !== "resolves").map((k) => ({ id: k.id, copies: k.copiesRecording })) : []}
          busy={busy}
          failure={failure}
          onCancel={close}
          onConfirm={(giveUp) =>
            void act(
              () => api.patchEncryptionPolicy({ forgetPrevious: { index: dialog.reference.index, source: dialog.reference.source, giveUpKeys: giveUp } }),
              "the reference was not forgotten"
            ).then((ok) => ok && mountedRef.current && close())
          }
        />
      ) : null}

      {dialog?.kind === "reencrypt" ? (
        <ReencryptDialog
          selector={{ key: dialog.key.id }}
          onClose={() => { close(); reload(); }}
        />
      ) : null}

      {dialog?.kind === "suite" ? (
        <SuiteChangeFlow
          suite={dialog.suite}
          start={dialog.start}
          hasActiveKey={active !== null}
          onChanged={reload}
          onClose={close}
        />
      ) : null}

      {dialog?.kind === "bundle" ? (
        <BundleDialog
          keyId={dialog.key.id}
          onCancel={close}
          onDone={() => { reload(); close(); }}
        />
      ) : null}
    </section>
  );
}

function EnableDialog({
  hasActiveKey, busy, failure, onCancel, onEnable
}: {
  hasActiveKey: boolean;
  busy: boolean;
  failure: string | null;
  onCancel(): void;
  onEnable(external: ReturnType<typeof referenceOf>): void;
}) {
  const [holder, setHolder] = useState<"managed" | "external">("managed");
  const [draft, setDraft] = useState<ReferenceDraft>(EMPTY_REFERENCE);
  const reference = referenceOf(draft);
  const commands =
    holder === "managed"
      ? [...(hasActiveKey ? [] : [keyCreateCommand()]), policyPatchCommand({ mode: "required", keyProvider: { managed: true } })]
      : [policyPatchCommand({ mode: "required", keyProvider: reference ? { external: reference } : undefined })];
  return (
    <ConfirmationDialog
      open
      eyebrow="Retained-copy encryption"
      title="Enable retained-copy encryption"
      confirmLabel={holder === "managed" ? "Enable and create key" : "Enable"}
      disabled={busy || (holder === "external" && reference === null)}
      onCancel={onCancel}
      onConfirm={() => onEnable(holder === "external" ? reference : null)}
    >
      <fieldset style={{ border: 0, padding: 0, margin: 0 }}>
        <legend style={{ fontWeight: 600, marginBottom: 6 }}>Who holds the key?</legend>
        <InfoTooltip id="encryption.keyProvider" block>
          <div role="radiogroup" aria-label="Who holds the key" style={{ display: "flex", flexDirection: "column", gap: 8 }}>
            <label style={{ display: "flex", gap: 8, alignItems: "flex-start" }}>
              <input type="radio" name="encryption-holder" checked={holder === "managed"} onChange={() => setHolder("managed")} />
              <span>
                <strong>A key this deployment manages</strong> (default)
                <span style={{ display: "block", color: "var(--text-2)", fontSize: "var(--text-sm)" }}>
                  Created now, kept as a file only this service can read, in a retained_copy_keys folder beside config.yaml. Anyone who can read that file can read the copies, so the recovery bundle you export next is what moves the key off this host.
                </span>
              </span>
            </label>
            <label style={{ display: "flex", gap: 8, alignItems: "flex-start" }}>
              <input type="radio" name="encryption-holder" checked={holder === "external"} onChange={() => setHolder("external")} />
              <span>
                <strong>A key I keep elsewhere</strong>
                <span style={{ display: "block", color: "var(--text-2)", fontSize: "var(--text-sm)" }}>
                  A file path, an environment variable or a command that prints the key. You give a reference; the key itself is never typed or pasted here.
                </span>
              </span>
            </label>
          </div>
        </InfoTooltip>
      </fieldset>
      {holder === "external" ? <ExternalReferenceFields idPrefix="enable" draft={draft} onChange={setDraft} disabled={busy} /> : null}
      <p style={{ margin: 0, color: "var(--text-2)", fontSize: "var(--text-sm)" }}>
        Nothing else to decide. The format is the build's and is recorded against every copy.
      </p>
      <CommandEcho label="Equivalent command" commands={commands} />
      {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
    </ConfirmationDialog>
  );
}

function ExternalDialog({
  busy, failure, current, onCancel, onSave
}: {
  busy: boolean;
  failure: string | null;
  current: { source: string; copies: number } | null;
  onCancel(): void;
  onSave(external: NonNullable<ReturnType<typeof referenceOf>>, keep: boolean): void;
}) {
  const [draft, setDraft] = useState<ReferenceDraft>(EMPTY_REFERENCE);
  const [keep, setKeep] = useState(current !== null && current.copies > 0);
  const keepId = useId();
  const reference = referenceOf(draft);
  const keeping = current !== null && keep;
  return (
    <ConfirmationDialog
      open
      eyebrow="External key reference"
      title="Use an external key reference"
      confirmLabel="Save reference"
      disabled={busy || reference === null}
      onCancel={onCancel}
      onConfirm={() => reference && onSave(reference, keeping)}
    >
      <p style={{ margin: 0 }}>
        The reference is resolved when a copy is written or verified. Its value is never shown here and never stored in the configuration or the catalog.
      </p>
      <ExternalReferenceFields idPrefix="external" draft={draft} onChange={setDraft} disabled={busy} />
      {current ? (
        <div className="ekeep">
          <div className="ekeep__row">
            <FieldHelp label="Keep the current reference" help={FIELD_HELP.encryptionKeepPrevious}>
              {(helpId) => (
                <input id={keepId} type="checkbox" aria-describedby={helpId} checked={keep} disabled={busy} onChange={(e) => setKeep(e.target.checked)} />
              )}
            </FieldHelp>
            <InfoTooltip id="encryption.previous.keep">
              <label htmlFor={keepId}>Keep the current reference for reading copies already written</label>
            </InfoTooltip>
          </div>
          <p className="ekeep__why">
            <span className="mono">{clipText(current.source)}</span>
            {" moves into Kept for reading. New copies go under the new reference's key. " +
              (current.copies > 0
                ? "The " + current.copies + (current.copies === 1 ? " copy" : " copies") + " under the old key"
                : "Copies already written under the old key") +
              " stay readable until you re-encrypt them and retire their key."}
          </p>
        </div>
      ) : null}
      <CommandEcho label="Equivalent command" commands={[policyPatchCommand({ keyProvider: reference ? { external: reference } : undefined, keepPrevious: keeping })]} />
      {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
    </ConfirmationDialog>
  );
}

function RetireDialog({
  keyId, copies, busy, refusal, onCancel, onReencrypt, onRetire
}: {
  keyId: string;
  copies: number;
  busy: boolean;
  refusal: string | null;
  onCancel(): void;
  onReencrypt(): void;
  onRetire(): void;
}) {
  return (
    <ConfirmationDialog
      open
      destructive
      eyebrow="Retire key"
      title={"Retire " + keyId + "?"}
      confirmLabel="Retire key"
      disabled={busy || refusal !== null}
      onCancel={onCancel}
      onConfirm={onRetire}
    >
      {copies > 0 ? (
        <div className="eretire-count" data-retire-count="">
          <p style={{ margin: 0 }}>
            {copies + " active " + (copies === 1 ? "copy still records " : "copies still record ") + clipText(keyId) + ", so retiring it now is refused. Move " +
              (copies === 1 ? "it" : "them") + " under the active key first. The dry run says per copy whether it can move and what it would read and write."}
          </p>
          <InfoTooltip id="encryption.key.reencrypt">
            <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={onReencrypt}>
              Re-encrypt these copies…
            </button>
          </InfoTooltip>
        </div>
      ) : null}
      <p style={{ margin: 0 }}>
        A key that no active copy records can be retired. If one still does, the engine refuses and names the copies, because retiring the key would make them unreadable.
      </p>
      <CommandEcho
        label="Equivalent command"
        commands={copies > 0 ? [keyRetireCommand(keyId), reencryptCommand({ key: keyId, dryRun: true })] : [keyRetireCommand(keyId)]}
      />
      {refusal ? (
        <p role="alert" data-retire-refusal="" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{refusal}</p>
      ) : null}
    </ConfirmationDialog>
  );
}
