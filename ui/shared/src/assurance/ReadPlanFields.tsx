import type { AssurancePriority, AssuranceReads } from "@shared/api/contracts";
import { FieldHelp } from "@shared/components/FieldHelp";
import { FIELD_HELP } from "@shared/components/fieldHelpCopy";
import { decimalBytes, percent } from "@shared/utilities/format";
import { coverageWarning, daysOrHours, yearlyShare } from "./readPlan";
import type { ReadPlanDraft } from "./readPlan";

const MUTED = { color: "var(--text-2)", fontSize: "var(--text-sm)" } as const;

interface Props {
  draft: ReadPlanDraft;
  saved: ReadPlanDraft;
  onChange: (patch: Partial<ReadPlanDraft>) => void;
  readOnly: boolean;
  reads: AssuranceReads | null;
  scope: "deployment" | "set";
}

function driveNote(drive: AssuranceReads["drive"]): string {
  if (drive?.kind === "ssd") return "Flash wears from writes. These checks only read, so on this drive they cost bandwidth and heat, not rated life.";
  if (drive?.kind === "hdd" && drive.ratedWorkloadTbPerYear) return "A hard disk's yearly workload rating counts reads and writes together.";
  if (drive?.kind === "unknown" && drive.reason) return drive.reason;
  return "This drive's yearly workload rating is not known here. Hard disks are rated for reads and writes together. Flash wears from writes.";
}

export function ReadPlanFields({ draft, saved, onChange, readOnly, reads, scope }: Props) {
  const rated = reads?.drive?.kind === "hdd" ? reads.drive.ratedWorkloadTbPerYear : undefined;
  const warning = reads && draft.priority === "drive_life" ? coverageWarning(reads) : null;
  const unsaved = draft.rate !== saved.rate || draft.budget !== saved.budget;

  return (
    <>
      <div style={{ display: "flex", gap: 14, flexWrap: "wrap", alignItems: "flex-start" }}>
        <FieldHelp label="Priority" help={FIELD_HELP.assuranceReadPriority}>
          {(helpId) => (
            <select className="input" aria-label="Priority" aria-describedby={helpId} value={draft.priority} disabled={readOnly}
              onChange={(e) => onChange({ priority: e.target.value as AssurancePriority })}>
              <option value="drive_life">Drive life</option>
              <option value="integrity">Integrity</option>
            </select>
          )}
        </FieldHelp>
        {scope === "deployment" ? (
          <>
            <FieldHelp label="Read rate limit" help={FIELD_HELP.assuranceReadRate}>
              {(helpId) => (
                <input className="input input--mono" aria-label="Read rate limit" aria-describedby={helpId} value={draft.rate} disabled={readOnly}
                  placeholder={draft.priority === "integrity" ? "no limit" : "40MiB"} style={{ width: 100 }} onChange={(e) => onChange({ rate: e.target.value })} />
              )}
            </FieldHelp>
            <FieldHelp label="Daily read budget" help={FIELD_HELP.assuranceReadBudget}>
              {(helpId) => (
                <input className="input input--mono" aria-label="Daily read budget" aria-describedby={helpId} value={draft.budget} disabled={readOnly || draft.priority === "integrity"}
                  placeholder="default" style={{ width: 100 }} onChange={(e) => onChange({ budget: e.target.value })} />
              )}
            </FieldHelp>
          </>
        ) : null}
      </div>
      {scope === "set" ? (
        <>
          {[["Read rate limit", draft.rate || "default"], ["Daily read budget", draft.budget || "default"]].map(([label, value]) => (
            <div key={label} className="aknob" data-testid="host-knob" data-scope="deployment-wide">
              <span className="aknob__scope">Deployment-wide</span>
              <span>{label}</span>
              <b className="mono">{value}</b>
            </div>
          ))}
        </>
      ) : null}
      {reads && reads.modes.length > 0 ? (
        <div data-testid="read-cost" data-local-bytes={reads.localBytes} style={{ display: "flex", flexDirection: "column", gap: 6 }}>
          {reads.modes.map((c) => {
            const share = yearlyShare(c.bytesPerDay, rated);
            return (
              <div key={c.priority} data-testid={"cost-" + c.priority} data-selected={String(draft.priority === c.priority)}
                style={{ ...MUTED, borderLeft: "3px solid " + (draft.priority === c.priority ? "var(--accent)" : "var(--border)"), paddingLeft: 8 }}>
                <b style={{ color: "var(--text)" }}>{(c.priority === "integrity" ? "Integrity" : "Drive life") + (draft.priority === c.priority ? " (chosen)" : "")}</b>
                {": reads " + (c.bytesPerDayIsUpperBound ? "up to " : "about ") + decimalBytes(c.bytesPerDay) + " a day (" + decimalBytes(reads.localBytes) + " of enabled sets). "}
                {c.mostBytesPerDay > 0 ? "The settings cap it at " + decimalBytes(c.mostBytesPerDay) + " a day. " : ""}
                {"A write, truncation or replacement is found within " + daysOrHours(c.metadataChangeFoundWithinSeconds) + " without reading content. A flipped bit that leaves the metadata alone can go unnoticed for "
                  + (c.longestUndetectedIsLowerBound ? "at least " : "up to ") + daysOrHours(c.longestUndetectedSeconds) + "."}
                {share !== null && rated ? (
                  <span data-testid={"cost-share-" + c.priority}>
                    {" " + (share >= 1 ? share.toFixed(1) + " times the " + rated + " TB a year" : percent(share) + " of the " + rated + " TB a year") + " this drive is rated for."}
                  </span>
                ) : null}
              </div>
            );
          })}
          <div style={MUTED} data-testid="cost-drive-note">{driveNote(reads.drive)}</div>
          {unsaved ? <div style={MUTED} data-testid="cost-unsaved">These figures are for the saved read rate and budget. Save to see what the new ones would read.</div> : null}
        </div>
      ) : null}
      {warning ? <div role="alert" data-testid="coverage-warning" style={{ color: "var(--text)" }}>{warning}</div> : null}
    </>
  );
}