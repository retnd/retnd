import "./assurance.css";
import { useEffect, useState } from "react";
import { useApi } from "@shared/api/ApiContext";
import type { AssuranceReads } from "@shared/api/contracts";
import { decimalBytes, clock, relativeAge } from "@shared/utilities/format";
import { coverageWarning, daysOrHours, yearlyRatingLine } from "./readPlan";

const LABEL: Record<string, string> = {
  reconcile: "Reconcile",
  scrub: "Scrub",
  recovery_test: "Recovery test",
  validator: "Validator",
  transfer: "Transfer",
  delete_gate: "Check before a remote delete"
};
const MUTED = { color: "var(--text-2)", fontSize: "var(--text-sm)" } as const;

export function AssuranceReadsCard() {
  const api = useApi();
  const [reads, setReads] = useState<AssuranceReads | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let live = true;
    api.getAssuranceReads().then((r) => { if (live) setReads(r); }, () => { if (live) setFailed(true); });
    return () => { live = false; };
  }, [api]);

  const total = reads ? reads.bytesToday.reduce((n, r) => n + r.bytes, 0) : 0;
  const counted = reads ? Math.max(new Date(reads.since || reads.generatedAt).getTime(), new Date(reads.generatedAt).setHours(0, 0, 0, 0)) : 0;
  const hoursCounted = reads ? (new Date(reads.generatedAt).getTime() - counted) / 3_600_000 : 24;
  const yearlyLine = reads ? yearlyRatingLine(reads.drive, total, hoursCounted) : null;
  const warning = reads ? coverageWarning(reads) : null;
  const midnight = reads ? new Date(reads.generatedAt).setHours(0, 0, 0, 0) : 0;
  const since = reads?.since && new Date(reads.since).getTime() > midnight ? reads.since : null;

  return (
    <section className="card" aria-label="Bytes read" data-testid="assurance-reads">
      <div className="card__header"><h2 className="eyebrow">{"Bytes read today" + (since ? " since " + clock(since) : "")}</h2></div>
      <div className="card__body" style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        {failed ? <p style={{ margin: 0 }} data-testid="reads-unavailable">This server does not report what retnd reads yet, so nothing is claimed here.</p> : null}
        {reads ? (
          <>
            <div data-testid="reads-by-op" style={{ display: "flex", flexWrap: "wrap", gap: 14 }}>
              {reads.bytesToday.map((r) => (
                <div key={r.op} data-testid={"reads-op-" + r.op} style={{ display: "flex", flexDirection: "column", gap: 2 }}>
                  <span className="aclaim__lab">{LABEL[r.op] ?? r.op}</span>
                  <b>{decimalBytes(r.bytes)}</b>
                </div>
              ))}
            </div>
            <div style={MUTED}>{decimalBytes(total) + " read today in total, counted by retnd itself as it reads."}</div>
            {yearlyLine ? <div data-testid="reads-yearly-rating">{yearlyLine}</div> : null}
            <div data-testid="reads-budget">
              {reads.budget.bytesPerDay
                ? "Daily budget " + decimalBytes(reads.budget.bytesPerDay) + ", " + decimalBytes(reads.budget.remainingBytes ?? 0) + " left in the last 24 hours."
                : "No daily budget is set, so the scrub is paced only by its cadence."}
              {reads.readRateLimit ? " Reads are limited to " + decimalBytes(reads.readRateLimit) + " a second." : ""}
            </div>
            {warning ? <div role="alert" data-testid="reads-budget-warning">{warning}</div> : null}
            <div style={{ display: "flex", flexDirection: "column", gap: 4 }}>
              {reads.sets.map((s) => {
                const overdue = s.coverageAgeSeconds !== null && reads.scrubCadenceSeconds > 0 && s.coverageAgeSeconds > reads.scrubCadenceSeconds;
                return (
                  <div key={s.backupSetId} data-testid={"reads-coverage-" + s.backupSetId} data-overdue={String(overdue)}>
                    <span className="mono">{s.backupSetId}</span>
                    {s.coverageAgeSeconds === null
                      ? ": no copy has had its content checked yet."
                      : ": the oldest content check is " + daysOrHours(s.coverageAgeSeconds) + " old"}
                    {overdue ? ", older than the " + daysOrHours(reads.scrubCadenceSeconds) + " cadence." : s.coverageAgeSeconds === null ? "" : "."}
                  </div>
                );
              })}
            </div>
            <div data-testid="reads-last-full" style={MUTED}>
              {reads.lastFullCoverageAt ? "The last pass that covered every copy finished " + relativeAge(reads.lastFullCoverageAt) + "." : "No pass has covered every copy yet."}
            </div>
          </>
        ) : null}
      </div>
    </section>
  );
}