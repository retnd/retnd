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

export function ForgetDialog({
  reference, busy, failure, onCancel, onConfirm
}: {
  reference: KeptReference;
  busy: boolean;
  failure: string | null;
  onCancel(): void;
  onConfirm(): void;
}) {
  return (
    <ConfirmationDialog
      open
      eyebrow="Kept for reading"
      title="Forget this reference?"
      confirmLabel="Forget"
      disabled={busy}
      onCancel={onCancel}
      onConfirm={onConfirm}
    >
      <p style={{ margin: 0 }}>
        {"Remove " + clipText(reference.source) + " from the references kept for reading? Copies under its key would stop opening."}
      </p>
      <CommandEcho label="Equivalent command" commands={[policyPatchCommand({ forgetPrevious: reference.source })]} />
      {failure ? <p role="alert" style={{ margin: 0, color: "var(--danger)", fontWeight: 600 }}>{failure}</p> : null}
    </ConfirmationDialog>
  );
}
