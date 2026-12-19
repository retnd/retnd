import { useState } from "react";
import { useMounted } from "@shared/hooks/useMounted";
import { useApi } from "@shared/api/ApiContext";
import { acknowledgeInsecureTransport } from "@shared/api/client";
import { apiErrorOf, describeFailure } from "@shared/api/failure";
import { Acknowledgement } from "@shared/components/Acknowledgement";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { HelpField } from "@shared/components/FieldHelp";
import { FIELD_HELP } from "@shared/components/fieldHelpCopy";
import { GateNotice } from "@shared/components/GateNotice";
import { StepUpPassword, stepUpMessage } from "@shared/components/StepUpFields";
import { useDestructiveGate } from "@shared/hooks/useDestructiveGate";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { passphraseConfirmExportCommand, passphraseExportCommand } from "@shared/pages/repositoryCommands";

export function PassphraseDialog({
  domain,
  mode,
  onClose,
  onChanged
}: {
  domain: string;
  mode: "export" | "confirm";
  onClose(): void;
  onChanged(): void;
}) {
  const api = useApi();
  const gate = useDestructiveGate();
  const mountedRef = useMounted();
  const [step, setStep] = useState<1 | 2>(mode === "export" ? 1 : 2);
  const [destination, setDestination] = useState("");
  const [password, setPassword] = useState("");
  const [kept, setKept] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  const title = mode === "export" ? "Export the passphrase of " + domain : "Confirm the passphrase of " + domain + " is kept";
  const needsPassword = gate.state === "open" && gate.stepUpRequired;
  const shut = gate.state === "shut";

  const fail = (e: unknown) => {
    if (!mountedRef.current) return;
    setBusy(false);
    setFailure(stepUpMessage(apiErrorOf(e)?.code, "passphrase") ?? describeFailure(e, "That did not work.").message);
  };

  const exportIt = async () => {
    setBusy(true);
    setFailure(null);
    if (needsPassword && gate.insecureTransportAckRequired && !(await acknowledgeInsecureTransport())) {
      if (!mountedRef.current) return;
      setBusy(false);
      setFailure(stepUpMessage("INSECURE_TRANSPORT_ACK_REQUIRED", "passphrase"));
      return;
    }
    if (!mountedRef.current) return;
    api.exportRepositoryPassphrase(domain, destination.trim(), needsPassword ? { stepUpPassword: password } : undefined).then(() => {
      if (!mountedRef.current) return;
      setBusy(false);
      setPassword("");
      setStep(2);
      onChanged();
    }, fail);
  };

  const confirmIt = () => {
    setBusy(true);
    setFailure(null);
    api.confirmRepositoryPassphraseExport(domain).then(() => {
      if (!mountedRef.current) return;
      setBusy(false);
      onChanged();
      onClose();
    }, fail);
  };

  return (
    <ConfirmationDialog
      open
      eyebrow={step === 1 ? "Step 1 of 2" : undefined}
      title={title}
      confirmLabel={step === 1 ? "Export" : "Confirm it is kept"}
      cancelLabel={step === 1 ? "Cancel" : "Close"}
      disabled={
        busy ||
        (step === 1
          ? shut || !destination.trim().startsWith("/") || (needsPassword && password === "")
          : !kept)
      }
      onCancel={onClose}
      onConfirm={step === 1 ? exportIt : confirmIt}
    >
      {step === 1 ? (
        <>
          <p style={{ margin: 0 }}>
            {"The engine writes the passphrase once, to a file you name on its own machine. retnd cannot hand the file to a browser, so you have to copy it off this machine yourself once it is written."}
          </p>
          <GateNotice
            gate={gate}
            headline="Exporting the passphrase is refused over HTTP on this deployment"
            command={passphraseExportCommand(domain, "")}
          />
          <HelpField label="Write the file to" help={FIELD_HELP.repositoryPassphraseExportPath}>
            {(helpId) => (
              <input
                className="input input--mono"
                aria-describedby={helpId}
                value={destination}
                placeholder="/config/exports/vault.passphrase"
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setDestination(e.target.value)}
              />
            )}
          </HelpField>
          {needsPassword ? <StepUpPassword act="passphrase" id="passphrase-step-up" password={password} onPassword={setPassword} /> : null}
          <CommandEcho label="The same act from a terminal" commands={[passphraseExportCommand(domain, destination.trim())]} />
        </>
      ) : (
        <>
          {mode === "export" ? (
            <div data-testid="export-step" style={{ fontSize: "var(--text-xs)", color: "var(--text-2)" }}>Step 2 of 2</div>
          ) : null}
          <p style={{ margin: 0 }}>
            {"The file is written. Confirming is a statement, not an upload: say that you keep a copy somewhere other than this machine and can read it from there. Until you do, this domain reads Degraded."}
          </p>
          <Acknowledgement checked={kept} onChange={setKept}>
            {"I keep a copy somewhere other than this machine, and I can read it from there."}
          </Acknowledgement>
          <CommandEcho label="The same act from a terminal" commands={[passphraseConfirmExportCommand(domain)]} />
        </>
      )}
      {failure === null ? null : (
        <div role="alert" style={{ color: "var(--danger)", fontSize: "var(--text-sm)", fontWeight: 600 }}>{failure}</div>
      )}
    </ConfirmationDialog>
  );
}
