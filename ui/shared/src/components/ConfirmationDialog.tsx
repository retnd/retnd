import { useEffect, useId, useRef, useState } from "react";
import type { ReactNode } from "react";
import { useReturnFocus } from "@shared/hooks/useReturnFocus";

export function ConfirmationDialog(props: ConfirmationDialogProps) {
  if (!props.open) return null;
  return <OpenDialog key={props.confirmPhrase ?? ""} {...props} />;
}

interface ConfirmationDialogProps {
  open: boolean;
  eyebrow?: string;
  title: string;
  confirmLabel: string;
  cancelLabel?: string;
  destructive?: boolean;
  disabled?: boolean;
  confirmPhrase?: string;
  confirmPhraseLabel?: ReactNode;
  onConfirm(): void;
  onCancel(): void;
  children: ReactNode;
}

const openDialogs: string[] = [];

function OpenDialog({
  eyebrow,
  title,
  confirmLabel,
  cancelLabel = "Cancel",
  destructive = false,
  disabled = false,
  confirmPhrase,
  confirmPhraseLabel = "Type the name to confirm",
  onConfirm,
  onCancel,
  children
}: ConfirmationDialogProps) {
  useReturnFocus();
  const cancelRef = useRef<HTMLButtonElement>(null);
  const titleId = useId();
  const [typed, setTyped] = useState("");

  const phraseSatisfied = confirmPhrase === undefined || typed === confirmPhrase;

  useEffect(() => {
    cancelRef.current?.focus();
  }, []);

  useEffect(() => {
    openDialogs.push(titleId);
    return () => {
      openDialogs.splice(openDialogs.lastIndexOf(titleId), 1);
    };
  }, [titleId]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && openDialogs[openDialogs.length - 1] === titleId) onCancel();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onCancel, titleId]);

  return (
    <div className="dialog-scrim" onClick={(e) => e.target === e.currentTarget && onCancel()}>
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className={"dialog" + (destructive ? " dialog--destructive" : "")}
        style={{ maxWidth: 476 }}
      >
        <div style={{ padding: "20px 22px 0" }}>
          {eyebrow ? (
            <div
              className="eyebrow"
              style={{
                color: destructive ? "var(--danger)" : "var(--text-3)",
                fontSize: "var(--text-xs)", letterSpacing: "0.09em"
              }}
            >
              {eyebrow}
            </div>
          ) : null}
          <h2 id={titleId} style={{ margin: "8px 0 0", fontSize: 18 }}>{title}</h2>
        </div>
        <div
          style={{
            padding: "14px 22px 20px", display: "flex", flexDirection: "column",
            gap: 12, fontSize: 13.5
          }}
        >
          {children}
          {confirmPhrase === undefined ? null : (
            <label className="field">
              <span className="field__label">{confirmPhraseLabel}</span>
              <input
                className="input input--mono"
                type="text"
                autoComplete="off"
                autoCorrect="off"
                autoCapitalize="none"
                spellCheck={false}
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
              />
            </label>
          )}
        </div>
        <div
          className="card__footer"
          style={{ display: "flex", justifyContent: "flex-end", gap: 9, borderRadius: "0 0 10px 10px" }}
        >
          <button ref={cancelRef} className="btn" onClick={onCancel}>{cancelLabel}</button>
          <button
            className={"btn " + (destructive ? "btn--destructive-confirm" : "btn--primary")}
            onClick={onConfirm}
            disabled={disabled || !phraseSatisfied}
          >
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
