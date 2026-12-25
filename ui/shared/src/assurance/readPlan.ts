import type { AssurancePolicy, AssurancePriority, AssuranceReads } from "@shared/api/contracts";
import { decimalBytes, duration, percent } from "@shared/utilities/format";
import { formatCadence } from "./duration";

const DAY = 86_400;
const SIZE_UNITS: Record<string, number> = {
  b: 1, kb: 1e3, mb: 1e6, gb: 1e9, tb: 1e12,
  kib: 1024, mib: 1024 ** 2, gib: 1024 ** 3, tib: 1024 ** 4
};

export function parseByteSize(text: string): number | null {
  const m = /^\s*(\d+(?:\.\d+)?)\s*([a-z]*)\s*$/i.exec(text);
  if (!m) return null;
  const spelled = m[2].toLowerCase();
  const unit = spelled === "" ? "b" : spelled.length === 1 && spelled !== "b" ? spelled + "b" : spelled;
  const factor = SIZE_UNITS[unit];
  return factor === undefined ? null : Math.round(Number(m[1]) * factor);
}

export function yearlyShare(bytesPerDay: number, ratedTbPerYear: number | undefined): number | null {
  if (!ratedTbPerYear || ratedTbPerYear <= 0) return null;
  return (bytesPerDay * 365) / (ratedTbPerYear * 1e12);
}

export function coverageWarning(reads: AssuranceReads): string | null {
  const life = reads.modes.find((m) => m.priority === "drive_life");
  if (!life || !reads.scrubCadenceSeconds || !reads.budget.bytesPerDay) return null;
  if (life.longestUndetectedSeconds <= reads.scrubCadenceSeconds + reads.pollIntervalSeconds) return null;
  return (
    "The budget of " + decimalBytes(reads.budget.bytesPerDay) + " a day cannot cover the " + formatCadence(reads.scrubCadenceSeconds) +
    " cadence: reading " + decimalBytes(reads.localBytes) + " takes about " + daysOrHours(life.longestUndetectedSeconds) + ", so some copies will wait past it."
  );
}

export function daysOrHours(seconds: number): string {
  return seconds >= DAY ? (seconds % DAY === 0 ? formatCadence(seconds) : (seconds / DAY).toFixed(1) + " days") : duration(seconds);
}

export function formatByteSize(n: number): string {
  for (const [unit, factor] of [["TB", 1e12], ["GB", 1e9], ["MB", 1e6], ["KB", 1e3], ["TiB", 1024 ** 4], ["GiB", 1024 ** 3], ["MiB", 1024 ** 2], ["KiB", 1024]] as const) {
    if (n >= factor && n % factor === 0) return n / factor + unit;
  }
  return String(n);
}

export interface ReadPlanDraft {
  priority: AssurancePriority;
  rate: string;
  budget: string;
}

export interface ReadPlanChanges {
  priority?: AssurancePriority;
  scrubMaxReadRate?: number | null;
  scrubReadBudgetPerDay?: number | null;
}

export const readPlanDraftOf = (p: AssurancePolicy): ReadPlanDraft => ({
  priority: p.priority ?? "drive_life",
  rate: p.scrub.maxReadRate === undefined ? "" : formatByteSize(p.scrub.maxReadRate),
  budget: p.scrub.readBudgetPerDay === undefined ? "" : formatByteSize(p.scrub.readBudgetPerDay)
});

export function readPlanChanges(draft: ReadPlanDraft, was: ReadPlanDraft): ReadPlanChanges {
  const changes: ReadPlanChanges = {};
  if (draft.priority !== was.priority) changes.priority = draft.priority;
  if (draft.rate !== was.rate) changes.scrubMaxReadRate = draft.rate.trim() === "" ? null : parseByteSize(draft.rate);
  if (draft.budget !== was.budget) changes.scrubReadBudgetPerDay = draft.budget.trim() === "" ? null : parseByteSize(draft.budget);
  return changes;
}

export function readPlanProblem(draft: ReadPlanDraft): string | null {
  if (draft.rate.trim() !== "" && parseByteSize(draft.rate) === null) return "The read rate limit needs a size such as 40MB, or 0 for no limit.";
  if (draft.budget.trim() !== "" && parseByteSize(draft.budget) === null) return "The daily read budget needs a size such as 100GB, or 0 for no budget.";
  return null;
}

export const priorityLabel = (p: AssurancePriority): string => (p === "integrity" ? "integrity" : "drive life");

export function yearlyRatingLine(drive: AssuranceReads["drive"], bytesToday: number, hoursCounted = 24): string | null {
  if (!drive || drive.kind === "ssd") return null;
  if (drive.kind === "unknown") return drive.reason ?? "retnd cannot tell which drive holds these files, so it cannot say how much of a yearly rating its reads use.";
  const hours = Math.min(24, Math.max(1, hoursCounted));
  const share = yearlyShare((bytesToday * 24) / hours, drive.ratedWorkloadTbPerYear);
  if (share === null || !drive.ratedWorkloadTbPerYear) return "This hard disk has no yearly workload rating known here, so the share its reads use is missing.";
  return (
    "At the pace of the last " + (hours === 1 ? "hour" : Math.round(hours) + " hours") + " retnd's reads would use " +
    (share >= 1 ? share.toFixed(1) + " times" : percent(share)) + " of the " + drive.ratedWorkloadTbPerYear +
    " TB a year the lowest rated hard disk is rated for. The rating counts reads and writes together."
  );
}
