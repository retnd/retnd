/**
 * Re-encrypt under current suite (EPIC T, issue #1318 over T2.2; design
 * docs/design/1318-suite-agility-ui.html, section 4).
 *
 * The dialog asks for the dry run the moment it opens. That first answer is
 * a proposal: each copy with the medium the engine would suggest. The
 * operator then picks the destination from those proposals, because the CLI
 * and the service never choose a medium for anybody (a run needs --to), and
 * the dialog asks for the dry run again scoped to that medium. Only that
 * scoped answer arms the run, and the button counts only the copies it says
 * will move: a copy already on the chosen medium comes back as a refusal
 * (same medium only) and is not counted.
 *
 * The run moves each copy to the chosen medium under the active suite and
 * key and retires the old copy only after the new one decrypt-verifies;
 * nothing here retires or deletes anything itself.
 */
import { useState } from "react";
import { useMounted } from "@shared/hooks/useMounted";
import { useApi } from "@shared/api/ApiContext";
import { describeFailure } from "@shared/api/failure";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { useAsync } from "@shared/hooks/useAsync";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { ReencryptPlanCopy } from "@shared/types/encryption";
import { ClippedText, clipText } from "./ClippedText";
import { reencryptCommand } from "./encryptionCommands";
import { byteLines } from "./keyStates";

interface KeyGroup {
  keyId: string;
  moving: ReencryptPlanCopy[];
  refused: ReencryptPlanCopy[];
}

function byKey(copies: ReencryptPlanCopy[]): KeyGroup[] {
  const groups = new Map<string, KeyGroup>();
  for (const c of copies) {
    const g = groups.get(c.keyId) ?? { keyId: c.keyId, moving: [], refused: [] };
    (c.refusal === null ? g.moving : g.refused).push(c);
    groups.set(c.keyId, g);
  }
  return [...groups.values()];
}

export type ReencryptSelector = { suite: string } | { key: string };

const COPY_ROWS = 20;

const TIER_REFUSAL = "tier_still_selects";

const WHOLE_VERDICTS_HEIGHT = "clamp(152px, calc(100vh - 650px), 380px)";

const refusedByTier = (c: ReencryptPlanCopy) => c.refusal === TIER_REFUSAL;

export function ReencryptDialog({ selector, onClose }: { selector: ReencryptSelector; onClose(): void }) {
  const api = useApi();
  const [to, setTo] = useState<string | null>(null);
  const subject = "suite" in selector ? selector.suite : selector.key;
  const byKeyId = "key" in selector;
  const proposal = useAsync(() => api.planReencrypt(selector), [api, subject, byKeyId]);
  const scoped = useAsync(() => (to === null ? Promise.resolve(null) : api.planReencrypt({ ...selector, to })), [api, subject, byKeyId, to]);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [started, setStarted] = useState<string | null>(null);
  const mountedRef = useMounted();

  const proposed = proposal.data?.copies ?? [];
  const destinations = [...new Set(proposed.filter((c) => c.refusal === null).map((c) => c.to).filter((t): t is string => t !== null))];
  // A scoped answer still in flight for an earlier choice is not shown as this one's.
  const current = to !== null && !scoped.loading ? scoped.data : null;
  const copies = current?.copies ?? proposed;
  const moving = current ? current.copies.filter((c) => c.refusal === null).length : 0;
  const error = scoped.error ?? proposal.error;
  const allRefusedByTier = proposed.length > 0 && proposed.every(refusedByTier);
  const wholeVerdicts = copies.some(refusedByTier);

  const run = async () => {
    if (to === null) return;
    setBusy(true);
    setFailure(null);
    try {
      const r = await api.startReencrypt({ ...selector, to });
      if (mountedRef.current) setStarted(r.operationId);
    } catch (e) {
      if (mountedRef.current) setFailure(describeFailure(e, "the re-encryption was not started").message);
    } finally {
      if (mountedRef.current) setBusy(false);
    }
  };

  return (
    <ConfirmationDialog
      open
      eyebrow="Encryption"
      title={byKeyId ? "Re-encrypt the copies under " + clipText(subject) : "Re-encrypt under current suite"}
      confirmLabel={started ? "Close" : current ? "Re-encrypt " + moving + (moving === 1 ? " copy" : " copies") : "Choose a destination"}
      disabled={busy || (!started && (current === null || moving === 0))}
      onCancel={onClose}
      onConfirm={() => (started ? onClose() : void run())}
    >
      <CommandEcho label="Dry run" commands={[reencryptCommand({ ...selector, to: to ?? undefined, dryRun: true })]} />
      {error ? (
        <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{clipText(error.message)}</p>
      ) : proposal.data === null ? (
        <p style={{ margin: 0, color: "var(--text-2)" }}>Asking the engine for a dry run. Nothing moves until you choose a destination and press Re-encrypt.</p>
      ) : (
        <div data-reencrypt-plan="" style={{ display: "flex", flexDirection: "column", gap: 8 }}>
          {destinations.length === 0 ? (
            <p style={{ margin: 0 }}>
              {"No copy under " + clipText(subject) + " can move: " + (allRefusedByTier ? "refused by a retention tier." : "the engine proposed no destination.")}
            </p>
          ) : (
            <InfoTooltip id="encryption.reencrypt" block>
              <div role="radiogroup" aria-label="Destination" className="echoice" data-reencrypt-destinations="">
                {destinations.map((d) => (
                  <label key={d}>
                    <input type="radio" name="reencrypt-destination" checked={to === d} disabled={busy || started !== null} onChange={() => setTo(d)} />
                    <span className="mono">{clipText(d)}</span>
                  </label>
                ))}
              </div>
            </InfoTooltip>
          )}
          <p style={{ margin: 0 }}>
            {current
              ? "Dry run onto " + clipText(to ?? "") + ": " + current.copies.length + (current.copies.length === 1 ? " copy" : " copies") + " under " + clipText(subject) + ", " +
                moving + " would move, " + (current.copies.length - moving) + " refused."
              : "Dry run: " + copies.length + (copies.length === 1 ? " copy" : " copies") + " under " + clipText(subject) +
                ". The engine never picks the medium: choose one of the destinations it proposed, and the dry run is asked again for that medium."}
          </p>
          {byKeyId ? (
            <div className="table-scroll" style={{ maxHeight: wholeVerdicts ? WHOLE_VERDICTS_HEIGHT : 152, overflowY: "auto" }}>
              <table className={wholeVerdicts ? "ekeys ekeys--verdicts" : "ekeys"} aria-label="Copies under this key">
                <thead>
                  <tr><th scope="col">Copy</th><th scope="col">From</th><th scope="col">Verdict</th></tr>
                </thead>
                <tbody>
                  {copies.slice(0, COPY_ROWS).map((c) => (
                    <tr key={c.artifactId + c.medium}>
                      <td><ClippedText value={c.artifactId} mono /></td>
                      <td>{clipText(c.medium)}</td>
                      <td>
                        {c.refusal === null
                          ? "would re-encrypt" + (c.to ? " to " + clipText(c.to) : "")
                          : "refused: " + (refusedByTier(c) ? (c.reason ?? c.refusal) : clipText(c.reason ?? c.refusal))}
                      </td>
                    </tr>
                  ))}
                  {copies.length > COPY_ROWS ? (
                    <tr><td colSpan={3}>{"and " + (copies.length - COPY_ROWS) + " more"}</td></tr>
                  ) : null}
                </tbody>
              </table>
            </div>
          ) : null}
          {current && byteLines(current).length > 0 ? (
            <ul data-reencrypt-bytes="" style={{ margin: 0, paddingLeft: 18, display: "flex", flexDirection: "column", gap: 2 }}>
              {byteLines(current).map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          ) : null}
          {byKeyId ? null : (
          <div className="table-scroll" style={wholeVerdicts ? { maxHeight: WHOLE_VERDICTS_HEIGHT, overflowY: "auto" } : undefined}>
            <table className="ekeys" aria-label="Dry run by key">
              <thead>
                <tr><th scope="col">Key</th><th scope="col">Moves</th><th scope="col">Refused</th></tr>
              </thead>
              <tbody>
                {byKey(copies).map((g) => (
                  <tr key={g.keyId}>
                    <td><ClippedText value={g.keyId} mono /></td>
                    <td>{g.moving.length}</td>
                    <td>
                      {g.refused.length === 0 ? "0" : (
                        <ul style={{ margin: 0, paddingLeft: 16 }}>
                          {[...new Set(g.refused.map((c) => c.reason ?? c.refusal ?? ""))].map((reason) => (
                            <li key={reason}>
                              {g.refused.filter((c) => (c.reason ?? c.refusal ?? "") === reason).length + ": "}
                              {g.refused.some((c) => refusedByTier(c) && (c.reason ?? c.refusal ?? "") === reason) ? reason : <ClippedText value={reason} />}
                            </li>
                          ))}
                        </ul>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          )}
          <p style={{ margin: 0, color: "var(--text-2)", fontSize: "var(--text-sm)" }}>
            Each copy moves to the chosen medium under the active suite and key. The old copy is retired only after the new one decrypt-verifies, and no plaintext is written to local disk.
          </p>
          {to !== null ? <CommandEcho label="Equivalent command" commands={[reencryptCommand({ ...selector, to })]} /> : null}
        </div>
      )}
      {started ? <p role="status" style={{ margin: 0, fontWeight: 600 }}>{"Started: operation " + clipText(started) + ". Its progress is in Activity."}</p> : null}
      {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
    </ConfirmationDialog>
  );
}
