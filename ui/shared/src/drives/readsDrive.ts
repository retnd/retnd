import type { AssuranceReads } from "@shared/api/contracts";
import type { DrivesReport } from "./types";

export function driveForReads(report: DrivesReport | null): AssuranceReads["drive"] {
  if (report === null || !report.enabled) return undefined;
  const hdd = report.drives.find((d) => d.kind === "hdd");
  if (hdd) {
    const rated = hdd.workload?.ratedTbPerYear ?? null;
    return rated !== null && rated > 0 ? { kind: "hdd", ratedWorkloadTbPerYear: rated } : { kind: "hdd" };
  }
  if (report.drives.some((d) => d.kind === "nvme" || d.kind === "ssd")) return { kind: "ssd" };
  const why = report.missing[0]?.why ?? report.drives.find((d) => d.missing.length > 0)?.missing[0]?.why ?? null;
  return {
    kind: "unknown",
    reason: why ?? "retnd could not tell which drive holds the files of the backup sets, so it cannot say how much of a yearly rating its reads use."
  };
}
