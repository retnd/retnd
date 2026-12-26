import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { EncryptionKey, KeptReference } from "@shared/types/encryption";
import { ClippedText } from "./ClippedText";
import { referenceUnresolved } from "./keyStates";

export function KeptReferences({
  kept, keys, readOnly, busy, onForget
}: {
  kept: KeptReference[];
  keys: EncryptionKey[];
  readOnly: boolean;
  busy: boolean;
  onForget(r: KeptReference): void;
}) {
  if (kept.length === 0) return null;
  return (
    <div className="ekept" data-kept-references="" role="group" aria-label="Kept for reading">
      <span className="ereadout__lab">Kept for reading</span>
      {kept.map((r) => {
        const holder = r.lastKeyId ? keys.find((k) => k.id === r.lastKeyId) : undefined;
        const copies = holder?.copiesRecording ?? 0;
        const unresolved = referenceUnresolved(r, keys);
        return (
          <div className="ekept__item" key={r.index + r.source} data-kept-reference="">
            <ClippedText value={r.source} mono />
            <span className="ekept__last" data-kept-last="">{r.lastKeyId ? "last yielded " + r.lastKeyId : "not resolved yet"}</span>
            {readOnly ? null : (
              <InfoTooltip id="encryption.previous.forget">
                <button type="button" className="btn btn--sm btn--quiet" disabled={busy || (copies > 0 && !unresolved)} onClick={() => onForget(r)}>
                  Forget
                </button>
              </InfoTooltip>
            )}
            {copies > 0 && !unresolved ? (
              <span className="ekept__off" data-forget-off="">
                {"Forget is off while " + r.lastKeyId + " has " + copies + (copies === 1 ? " copy: it would" : " copies: they would") + " stop opening."}
              </span>
            ) : unresolved ? (
              <span className="ekept__off" data-forget-note="">{r.lastKeyId === null ? "This reference has not resolved, so what it opens cannot be counted: Forget asks you to confirm." : "This reference no longer resolves, so what it opens cannot be counted: Forget asks you to confirm."}</span>
            ) : null}
          </div>
        );
      })}
    </div>
  );
}
