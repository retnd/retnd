import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { Icon } from "@shared/design-system/icons";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { EncryptionKey } from "@shared/types/encryption";
import { stamp } from "@shared/utilities/format";
import { holderWord, keyStateCopy, keyStateWord } from "./keyStates";

const GLYPH: Record<string, ReactNode> = {
  active: <Icon name="success" />,
  superseded: "\u25D0",
  retired: <Icon name="status-idle" />
};

const NOT_RESOLVED_YET = "not resolved yet: no backup cycle or alert pass has used this key";

const copiesWord = (n: number) => n + (n === 1 ? " copy" : " copies");

function checkLine(k: EncryptionKey): string | null {
  if (k.provider !== "external") return null;
  if (k.resolvability === "not_checked") return k.reason ?? NOT_RESOLVED_YET;
  if (k.resolvability === "resolves") return "resolves" + (k.checkedAt ? ", checked " + stamp(k.checkedAt) : "");
  return k.checkedAt ? "checked " + stamp(k.checkedAt) : null;
}

export function KeysTable({
  keys, supersedableIds, readOnly, busy, onSupersede, onReencrypt, onRetire
}: {
  keys: EncryptionKey[];
  supersedableIds: ReadonlySet<string>;
  readOnly: boolean;
  busy: boolean;
  onSupersede(k: EncryptionKey): void;
  onReencrypt(k: EncryptionKey): void;
  onRetire(k: EncryptionKey): void;
}) {
  return (
    <div className="table-scroll">
      <table className="ekeys ekeys--keys" aria-label="Keys">
        <thead>
          <tr>
            <th scope="col">Key</th>
            <th scope="col">Holder</th>
            <th scope="col">Created</th>
            <th scope="col">Status</th>
            <th scope="col">Copies</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        <tbody>
          {keys.map((k) => {
            const prompt = supersedableIds.has(k.id);
            const check = checkLine(k);
            const unresolved = !k.resolvable && k.resolvability !== "not_checked";
            return (
              <tr key={k.id} data-key-id={k.id} data-key-status={k.status} data-key-holder={k.provider ?? "managed"}>
                <td className="mono">{k.id}</td>
                <td>{holderWord(k)}</td>
                <td>{k.createdAt.slice(0, 10)}</td>
                <td>
                  <div className="ekey-status">
                    <span className="ekey-state" data-key-state-kind={k.status}>
                      <span className="ekey-state__glyph" aria-hidden="true">{GLYPH[k.status] ?? null}</span>
                      <span data-key-state="">{keyStateWord(k.status)}</span>
                    </span>
                    {unresolved ? <span className="ekey-flag" data-key-flag="">does not resolve</span> : null}
                    {k.resolvability === "not_checked" ? <span className="ekey-flag" data-key-flag="">not checked yet</span> : null}
                    {k.retiredAt ? <span className="ekey-note">{stamp(k.retiredAt)}</span> : null}
                    {prompt ? (
                      <span className="ekey-note" data-supersede-prompt="">no longer written by any provider</span>
                    ) : (
                      <span className="ekey-note" data-key-state-copy="">{keyStateCopy(k.status)}</span>
                    )}
                    {check ? <span className="ekey-note" data-key-check="">{check}</span> : null}
                  </div>
                </td>
                <td data-copies-recording={k.copiesRecording}>
                  {k.copiesRecording > 0 ? (
                    <Link to={"/backups?key=" + encodeURIComponent(k.id)}>
                      {copiesWord(k.copiesRecording) + (k.status === "superseded" ? " still under it" : "")}
                    </Link>
                  ) : (
                    copiesWord(0)
                  )}
                </td>
                <td>
                  {readOnly ? null : (
                    <div className="ekey-actions">
                      {prompt ? (
                        <InfoTooltip id="encryption.key.supersede">
                          <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={() => onSupersede(k)}>
                            Supersede
                          </button>
                        </InfoTooltip>
                      ) : null}
                      {k.status !== "active" && k.copiesRecording > 0 ? (
                        <InfoTooltip id="encryption.key.reencrypt">
                          <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={() => onReencrypt(k)}>
                            Re-encrypt…
                          </button>
                        </InfoTooltip>
                      ) : null}
                      {k.status === "superseded" ? (
                        <InfoTooltip id="encryption.key.retire">
                          <button type="button" className="btn btn--sm btn--destructive" disabled={busy} onClick={() => onRetire(k)}>
                            Retire
                          </button>
                        </InfoTooltip>
                      ) : null}
                    </div>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
