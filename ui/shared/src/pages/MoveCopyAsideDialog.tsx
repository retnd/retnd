import { useEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { useApi } from "@shared/api/ApiContext";
import { Acknowledgement } from "@shared/components/Acknowledgement";
import { Banner } from "@shared/components/Banner";
import { useMounted } from "@shared/hooks/useMounted";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { retryRefusalSentence } from "./retryIngestion";
import { retryMoveAsideCommand } from "./retryCommands";

const FOCUSABLE = "button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex='-1'])";
const TARGET = { minHeight: 44 } as const;

function asideDirOf(localPath: string): string {
  const cut = localPath.lastIndexOf("/");
  return (cut >= 0 ? localPath.slice(0, cut + 1) : "") + ".aside/";
}

export function MoveCopyAsideDialog({
  artifactId,
  localPath,
  sentence,
  readOnly = false,
  onClose
}: {
  artifactId: string;
  localPath: string;
  sentence: string;
  readOnly?: boolean;
  onClose(moved: boolean): void;
}) {
  const api = useApi();
  const mountedRef = useMounted();
  const [acknowledged, setAcknowledged] = useState(false);
  const [busy, setBusy] = useState(false);
  const [moved, setMoved] = useState(false);
  const [failure, setFailure] = useState("");
  const dialogRef = useRef<HTMLDivElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const opener = useRef<Element | null>(typeof document === "undefined" ? null : document.activeElement);
  const aside = asideDirOf(localPath);

  useEffect(() => {
    cancelRef.current?.focus();
    const back = opener.current;
    return () => {
      if (back instanceof HTMLElement && back.isConnected && !back.hasAttribute("disabled")) {
        back.focus();
        return;
      }
      const heading = document.querySelector("main h1, h1") as HTMLElement | null;
      if (!heading) return;
      if (!heading.hasAttribute("tabindex")) heading.setAttribute("tabindex", "-1");
      heading.focus();
    };
  }, []);

  useEffect(() => {
    if (moved) titleRef.current?.focus();
  }, [moved]);

  const close = () => {
    if (!busy) onClose(moved);
  };

  const move = () => {
    setBusy(true);
    setFailure("");
    api
      .retryFailedIngestion(artifactId, undefined, { moveCopyAside: true })
      .then(() => {
        if (mountedRef.current) setMoved(true);
      })
      .catch((e: unknown) => {
        if (mountedRef.current) setFailure(retryRefusalSentence(e));
      })
      .finally(() => {
        if (mountedRef.current) setBusy(false);
      });
  };

  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      close();
      return;
    }
    if (e.key !== "Tab" || !dialogRef.current) return;
    const items = Array.from(dialogRef.current.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((el) => el.offsetParent !== null);
    if (items.length === 0) {
      e.preventDefault();
      dialogRef.current.focus();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    const at = items.indexOf(document.activeElement as HTMLElement);
    if (e.shiftKey && at <= 0) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && (at === -1 || at === items.length - 1)) {
      e.preventDefault();
      first.focus();
    }
  };

  return (
    <div className="dialog-scrim" onClick={(e) => e.target === e.currentTarget && close()}>
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="move-aside-title"
        className="dialog"
        tabIndex={-1}
        style={{ maxWidth: 720, width: "100%", outline: "none", display: "flex", flexDirection: "column", maxHeight: "calc(100vh - 48px)" }}
        onKeyDown={onKeyDown}
      >
        <div style={{ padding: "20px 22px 6px", flexShrink: 0 }}>
          <h2 id="move-aside-title" ref={titleRef} tabIndex={-1} style={{ margin: 0, fontSize: 18 }}>
            {moved ? "Moved aside and retried" : "Move the copy aside and retry"}
          </h2>
        </div>

        <div
          data-testid="move-aside-body"
          style={{ padding: "8px 22px", display: "grid", gap: 14, fontSize: "var(--text-sm)", overflowY: "auto", minHeight: 0, alignContent: "start" }}
        >
          <div role="status" aria-live="polite" data-testid="move-aside-result">
            {moved ? (
              <p style={{ margin: 0 }}>
                The copy and its sidecar are now in <span className="mono">{aside}</span>, under their names with the time of the move
                added, and the backup is back in the pipeline: the next cycle fetches it from the source again, checked against the
                size recorded when it was discovered. Nothing removes the moved files on its own.
              </p>
            ) : null}
          </div>

          {moved ? null : (
            <>
              <p style={{ margin: 0, color: "var(--text-2)" }}>{sentence}</p>
              <section aria-label="What happens" style={{ display: "grid", gap: 6 }}>
                <h3 className="eyebrow" style={{ margin: 0 }}>What happens</h3>
                <p style={{ margin: 0 }}>
                  The copy at <span className="mono">{localPath}</span> and its sidecar move into{" "}
                  <span className="mono">{aside}</span>, inside this backup set's own directory, and the retry is taken, so the next
                  cycle fetches the backup from the source again. That copy is checked against the size recorded when it was
                  discovered, so if the object on the source changed size since then, it is refused and the backup is FAILED again.
                  The moved copy is kept either way.
                </p>
                <p style={{ margin: 0 }}>
                  The moved files are kept, but retention and the capacity guard do not track them. Nothing removes it on its own: it
                  stays until you remove it with <span className="mono">retnd backups aside remove</span>.
                </p>
              </section>
              <Acknowledgement checked={acknowledged} onChange={setAcknowledged} disabled={busy}>
                Move the copy aside. I understand retention will not track it and it stays until I remove it.
              </Acknowledgement>
              {failure ? (
                <Banner tone="danger" dismissible={false} role="alert">
                  {failure}
                </Banner>
              ) : null}
              <CommandEcho label="Same thing from the terminal" commands={[retryMoveAsideCommand(artifactId)]} />
            </>
          )}
        </div>

        <div style={{ padding: "14px 22px 18px", display: "flex", justifyContent: "flex-end", gap: 10, borderTop: "1px solid var(--border)", marginTop: 12, flexShrink: 0, flexWrap: "wrap" }}>
          {moved ? (
            <button className="btn btn--strong-edge" style={TARGET} onClick={close}>Close</button>
          ) : (
            <>
              <button ref={cancelRef} className="btn btn--strong-edge" style={TARGET} onClick={close} disabled={busy}>Cancel</button>
              <button className="btn btn--primary" style={TARGET} onClick={move} disabled={readOnly || busy || !acknowledged}>
                {busy ? "Moving…" : "Move aside and retry"}
              </button>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
