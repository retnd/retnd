import { useState } from "react";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { CommandEcho } from "@shared/pages/CommandEcho";
import type { KeptReference } from "@shared/types/encryption";
import { clipText } from "./ClippedText";
import { keySupersedeCommand, policyPatchCommand } from "./encryptionCommands";

export function SupersedeDialog({
  keyId, busy, failure, onCancel, onConfirm
}: {
  keyId: string;
  busy: boolean;
  failure: string | null;
  onCancel(): void;
  onConfirm(): void;
}) {
  return (
    <ConfirmationDialog
      open
      eyebrow="Key lifecycle"
      title={"Supersede " + clipText(keyId) + "?"}
      confirmLabel="Supersede"
      cancelLabel="Not now"
      disabled={busy}
      onCancel={onCancel}
      onConfirm={onConfirm}
    >
      <p style={{ margin: 0 }}>
        {"Nothing new is written under " + clipText(keyId) + " from now on. Copies already under it stay readable while a reference that yields it is kept for reading. This cannot be undone."}
      </p>
      <CommandEcho label="Equivalent command" commands={[keySupersedeCommand(keyId)]} />
      {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
    </ConfirmationDialog>
  );
}

export interface GivenUpKey {
  id: string;
  copies: number;
}

export function GiveUpNotice({ keys, intro, accepted, onChange }: { keys: GivenUpKey[]; intro: string; accepted: boolean; onChange(accepted: boolean): void }) {
  return (
    <div className="egiveup" data-give-up="" role="group" aria-label="Copies that would stop opening">
      <p style={{ margin: 0 }}>{intro}</p>
      <ul style={{ margin: 0, paddingLeft: 18 }}>
        {keys.map((k) => (
          <li key={k.id} data-give-up-key={k.id}>
            {clipText(k.id) + ": " + k.copies + (k.copies === 1 ? " ACTIVE copy" : " ACTIVE copies")}
          </li>
        ))}
      </ul>
      <label className="egiveup__accept">
        <input type="checkbox" checked={accepted} onChange={(e) => onChange(e.target.checked)} />
        <span>{"I give up " + (keys.length === 1 ? "this key's copies" : "these keys' copies") + " for good: they will not open again."}</span>
      </label>
    </div>
  );
}

export function ForgetDialog({
  reference, stranded, busy, failure, onCancel, onConfirm
}: {
  reference: KeptReference;
  stranded: GivenUpKey[];
  busy: boolean;
  failure: string | null;
  onCancel(): void;
  onConfirm(giveUp: string[]): void;
}) {
  const [accepted, setAccepted] = useState(false);
  const [lastFailure, setLastFailure] = useState(failure);
  if (failure !== lastFailure) {
    setLastFailure(failure);
    if (failure) setAccepted(false);
  }
  const giveUp = accepted ? stranded.map((k) => k.id) : [];
  return (
    <ConfirmationDialog
      open
      eyebrow="Kept for reading"
      title="Forget this reference?"
      confirmLabel={stranded.length > 0 ? "Give up the copies and forget" : "Forget"}
      disabled={busy || (stranded.length > 0 && !accepted)}
      onCancel={onCancel}
      onConfirm={() => onConfirm(giveUp)}
    >
      <p style={{ margin: 0 }}>
        {"Remove " + clipText(reference.source) + " from the references kept for reading? Copies under its key would stop opening."}
      </p>
      {stranded.length > 0 ? (
        <GiveUpNotice
          keys={stranded}
          intro={(reference.lastKeyId === null ? "This reference has not resolved" : "This reference no longer resolves") + ", so what it opens cannot be counted, and no reference that resolves opens these keys' copies:"}
          accepted={accepted}
          onChange={setAccepted}
        />
      ) : null}
      <CommandEcho label="Equivalent command" commands={[policyPatchCommand({ forgetPrevious: reference.source, giveUpCopiesOf: giveUp })]} />
      {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
    </ConfirmationDialog>
  );
}
