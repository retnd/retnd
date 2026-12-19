import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { Icon } from "@shared/design-system/icons";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { EncryptionKey } from "@shared/types/encryption";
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
  const checked = k.checkedAt ? k.checkedAt.slice(0, 16).replace("T", " ") : null;
  if (k.resolvability === "resolves") return "resolves" + (checked ? ", checked " + checked : "");
  return checked ? "checked " + checked : null;
}

export function KeysTable({
  keys, supersedeNotes, managedWritten, readOnly, busy, onSupersede, onReencrypt, onRetire
}: {
  keys: EncryptionKey[];
  supersedeNotes: ReadonlyMap<string, string>;
  managedWritten: boolean;
  readOnly: boolean;
  busy: boolean;
  onSupersede(k: EncryptionKey): void;
  onReencrypt(k: EncryptionKey): void;
  onRetire(k: EncryptionKey): void;
}) {
  return (
    <div className="table-scroll">
      <table className="ekeys ekeys--keys" aria-label="Keys" role="table">
        <thead role="rowgroup">
          <tr role="row">
            <th scope="col" role="columnheader">Key</th>
            <th scope="col" role="columnheader">Holder</th>
            <th scope="col" role="columnheader">Created</th>
            <th scope="col" role="columnheader">Status</th>
            <th scope="col" role="columnheader">Copies</th>
            <th scope="col" role="columnheader">Actions</th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          {keys.map((k) => {
            const promptNote = supersedeNotes.get(k.id);
            const prompt = promptNote !== undefined;
            const check = checkLine(k);
            const unresolved = !k.resolvable && k.resolvability !== "not_checked";
            const canReencrypt = k.status !== "active" && k.copiesRecording > 0;
            const canRetire = k.status === "superseded";
            const hasActions = !readOnly && (prompt || canReencrypt || canRetire);
            return (
              <tr role="row" key={k.id} data-key-id={k.id} data-key-status={k.status} data-key-holder={k.provider ?? "managed"}>
                <td role="cell" className="mono" data-label="Key">{k.id}</td>
                <td role="cell" data-label="Holder">{holderWord(k)}</td>
                <td role="cell" data-label="Created">{k.createdAt.slice(0, 10)}</td>
                <td role="cell" data-label="Status">
                  <div className="ekey-status">
                    <span className="ekey-state" data-key-state-kind={k.status}>
                      <span className="ekey-state__glyph" aria-hidden="true">{GLYPH[k.status] ?? null}</span>
                      <span data-key-state="">{keyStateWord(k.status)}</span>
                    </span>
                    {unresolved ? <span className="ekey-flag" data-key-flag="">does not resolve</span> : null}
                    {k.resolvability === "not_checked" ? <span className="ekey-flag" data-key-flag="">not checked yet</span> : null}
                    {k.retiredAt ? <span className="ekey-note">{k.retiredAt.slice(0, 10)}</span> : null}
                    {prompt ? (
                      <span className="ekey-note" data-supersede-prompt="">{promptNote}</span>
                    ) : (
                      <span className="ekey-note" data-key-state-copy="">{keyStateCopy(k.status, k.provider === "external" || managedWritten)}</span>
                    )}
                    {check ? <span className="ekey-note" data-key-check="">{check}</span> : null}
                  </div>
                </td>
                <td role="cell" data-copies-recording={k.copiesRecording} data-label="Copies">
                  {k.copiesRecording > 0 ? (
                    <Link to={"/backups?key=" + encodeURIComponent(k.id)}>
                      {copiesWord(k.copiesRecording) + (k.status === "superseded" ? " still under it" : "")}
                    </Link>
                  ) : (
                    copiesWord(0)
                  )}
                </td>
                <td role="cell" data-label={hasActions ? "Actions" : undefined}>
                  {!hasActions ? null : (
                    <div className="ekey-actions">
                      {prompt ? (
                        <InfoTooltip id="encryption.key.supersede">
                          <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={() => onSupersede(k)}>
                            Supersede
                          </button>
                        </InfoTooltip>
                      ) : null}
                      {canReencrypt ? (
                        <InfoTooltip id="encryption.key.reencrypt">
                          <button type="button" className="btn btn--sm btn--strong-edge" disabled={busy} onClick={() => onReencrypt(k)}>
                            Re-encrypt…
                          </button>
                        </InfoTooltip>
                      ) : null}
                      {canRetire ? (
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
