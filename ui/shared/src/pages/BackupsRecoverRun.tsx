/**
 * The progress of one multi-file recovery (issue #1107): a line per backup, a
 * running total, one cancel, and a summary that says which failed and why.
 *
 * Cancel closes the connection, and the host stops after discarding the file it
 * was on: it either places a whole verified file or nothing, so a cancelled
 * run never leaves a half-written one. The page cannot see the host's last
 * word once the connection is gone, so every line that had not finished is
 * reported as not started.
 *
 * Leaving the dialog closes the connection too (#1592). The dialog is the only
 * place a run can be watched or stopped, so a run left going after it unmounts
 * would be one nobody can see the end of, and the engine already reads a
 * closed connection as a cancel: that is what a closed tab, a reload and Ctrl-C
 * in `retnd recover` do. So the dialog has one rule, the run lives as long as
 * the dialog showing it, and nothing it started touches its state once it has
 * gone.
 */
import { useEffect, useRef, useState } from "react";
import { useMounted } from "@shared/hooks/useMounted";
import type { StepUpOptions } from "@shared/api/contracts";
import { sourceHostRefusal } from "@shared/assurance/useSourceRecovery";
import { useApi } from "@shared/api/ApiContext";
import { runRecoverMany } from "@shared/assurance/recoverMany";
import type { RunItem, RunTarget } from "@shared/assurance/recoverMany";
import { bytes } from "@shared/utilities/format";
import { focusQuietly } from "@shared/tooltips/focusQuietly";

const WORDS: Record<RunItem["state"], string> = {
  queued: "Waiting",
  running: "Recovering",
  recovered: "Recovered",
  failed: "Failed",
  restoring: "Provider restore requested",
  cancelled: "Not started",
  excluded: "Not included"
};

export function BackupsRecoverRun({
  files, target, acknowledged, onClose, once, onSourceRefused
}: {
  files: Array<{ id: string; filename: string }>;
  target: RunTarget;
  acknowledged: boolean;
  onClose(): void;
  /** Hands over the password for the one request that starts the run
   *  (#1193's review), and forgets it. */
  once?(): StepUpOptions;
  /** A run onto the source host refused for the tick or the password: the
   *  bar that asked for them says why, not this dialog. */
  onSourceRefused?(code: string): void;
}) {
  const api = useApi();
  const [items, setItems] = useState<RunItem[]>(() => files.map((f) => ({ id: f.id, filename: f.filename, state: "queued" as const })));
  const [finished, setFinished] = useState(false);
  const abort = useRef(new AbortController());
  const [stopped, setStopped] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);
  const [manifest, setManifest] = useState<string | null>(null);
  const [progress, setProgress] = useState({ done: 0, total: 0 });
  const box = useRef<HTMLDivElement>(null);
  const started = useRef(false);

  useEffect(() => {
    const back = document.activeElement as HTMLElement | null;
    box.current?.focus();
    return () => {
      if (back) focusQuietly(back);
    };
  }, []);

  // The cleanup closes the run's connection only if the dialog is still gone
  // once the commit is over: strict mode's rehearsal (mount, unmount, mount
  // again, all in one commit) remounts before a microtask can run, and a
  // recovery that cancelled itself on start in development would be no
  // recovery at all.
  const mountedRef = useMounted();
  useEffect(() => {
    const run = abort.current;
    // The ref itself, read once the microtask runs: the value now is the
    // wrong one to read.
    const mounted = mountedRef;
    return () => {
      queueMicrotask(() => {
        if (!mounted.current) run.abort();
      });
    };
  }, [mountedRef]);

  useEffect(() => {
    // Strict mode runs effects twice; a recovery must start once.
    if (started.current) return;
    started.current = true;
    const stepUp = once?.() ?? {};
    void runRecoverMany(api, files.map((f) => f.id), target, acknowledged, abort.current.signal, {
      update: (id, patch) => { if (mountedRef.current) setItems((cur) => cur.map((x) => (x.id === id ? { ...x, ...patch } : x))); },
      progress: (done, total) => { if (mountedRef.current) setProgress({ done, total }); }
    }, stepUp).then((o) => {
      // Gone: the run was cancelled on the way out, and there is no dialog
      // left to tell, nor a bar to hand a refusal back to.
      if (!mountedRef.current) return;
      if (o.refusal && target.kind === "source" && onSourceRefused && sourceHostRefusal(o.code)) {
        onSourceRefused(o.code ?? "");
        return;
      }
      if (o.refusal) setRefusal(o.refusal);
      // A closed connection ends the stream without a last word: whatever
      // had not finished did not happen as far as this page can say.
      if (o.aborted || o.refusal) setItems((cur) => cur.map((x) => (x.state === "queued" || x.state === "running" ? { ...x, state: "cancelled" as const } : x)));
      if (o.result) setManifest(o.result.manifestPath ?? o.result.manifestKey ?? null);
      setFinished(true);
    });
  }, [api, files, target, acknowledged, once, onSourceRefused, mountedRef]);

  const n = (s: RunItem["state"]) => items.filter((x) => x.state === s).length;
  const done = n("recovered") + n("failed") + n("restoring") + n("excluded");
  const failed = items.filter((x) => x.state === "failed");
  const bytesDone = progress.done;

  return (
    <div className="dialog-scrim" style={{ gridTemplateColumns: "minmax(0, 1fr)" }}>
      <div
        ref={box}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-labelledby="bulk-run-title"
        className="dialog"
        data-phase={finished ? "finished" : "running"}
        style={{ maxWidth: 680, minWidth: 0 }}
      >
        <div style={{ padding: "20px 22px 0" }}>
          <h2 id="bulk-run-title" style={{ margin: 0, fontSize: 18 }}>Recovering backups</h2>
          <div className="mono" style={{ fontSize: "var(--text-sm)", color: "var(--text-2)", marginTop: 4 }}>
            {target.kind === "staging" ? "Staging name " + target.where : target.kind === "source" ? "Source host, new folder " + target.where : "Destination " + target.where}
          </div>
        </div>
        <div style={{ padding: "14px 22px 20px", display: "flex", flexDirection: "column", gap: 12, fontSize: 13.5 }}>
          <div data-testid="run-progress" role="status" aria-live="polite">
            {finished
              ? ""
              : (stopped ? "Cancelling after the current backup: " : "") + (done + 1 > items.length ? items.length : done + 1) + " of " + items.length + " in progress · " + done + " done · " + bytes(bytesDone) + " placed"}
          </div>
          <ul style={{ listStyle: "none", margin: 0, padding: 0, maxHeight: 320, overflowY: "auto", display: "flex", flexDirection: "column", gap: 4 }}>
            {items.map((x) => (
              <li key={x.id} data-state={x.state} className="runitem">
                <span className="mono" style={{ wordBreak: "break-all" }}>{x.filename}</span>
                <span className="runitem__state">{WORDS[x.state]}</span>
                {x.state === "failed" ? <span className="runitem__why">{x.reason}</span> : null}
                {x.state === "excluded" ? <span className="runitem__why">{x.reason}</span> : null}
                {x.state === "recovered" ? (
                  <span className="mono runitem__why" data-testid="placed-digest">{"sha256:" + x.sha256}</span>
                ) : null}
              </li>
            ))}
          </ul>
          {finished && refusal ? (
            <div role="alert" className="runfail" data-testid="run-refusal">
              <strong>Nothing was recovered</strong>
              <div>{refusal}</div>
            </div>
          ) : null}
          {finished && !refusal ? (
            <div data-testid="run-summary" role="status" className="aop">
              <strong>
                {n("recovered") + " recovered, " + failed.length + " failed" +
                  (n("restoring") ? ", " + n("restoring") + " restore requested" : "") +
                  (n("excluded") ? ", " + n("excluded") + " not included" : "") +
                  (n("cancelled") ? ", " + n("cancelled") + " not started (cancelled)" : "")}
              </strong>
              {manifest ? <div className="mono" style={{ wordBreak: "break-all" }}>{"Manifest: " + manifest}</div> : null}
              {n("restoring") ? <div>A restore was asked of the provider for each archived backup. Recover those again once they are readable.</div> : null}
              <div style={{ color: "var(--text-2)" }}>Each recovered file was matched to the digest recorded at ingest before the host placed it. Putting an application back stays yours to do.</div>
            </div>
          ) : null}
          {finished && failed.length > 0 ? (
            <div role="alert" className="runfail">
              <strong>{failed.length === 1 ? "1 backup was not recovered" : failed.length + " backups were not recovered"}</strong>
              <ul style={{ margin: "4px 0 0", paddingLeft: 18 }}>
                {failed.map((x) => <li key={x.id}><span className="mono">{x.filename}</span>{": " + x.reason}</li>)}
              </ul>
            </div>
          ) : null}
        </div>
        <div className="card__footer" style={{ display: "flex", justifyContent: "flex-end", gap: 9, borderRadius: "0 0 10px 10px" }}>
          {!finished ? (
            <button type="button" className="btn" disabled={stopped} onClick={() => { abort.current.abort(); setStopped(true); }}>Cancel remaining</button>
          ) : (
            <button type="button" className="btn btn--primary" onClick={onClose}>Close</button>
          )}
        </div>
      </div>
    </div>
  );
}
