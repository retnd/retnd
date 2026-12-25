import type { AssuranceReads } from "@shared/api/contracts";
import type { DrivesReport } from "./types";

export function driveForReads(report: DrivesReport | null): AssuranceReads["drive"] {
  if (report === null || !report.enabled) return undefined;
  const disks = report.drives.filter((d) => d.kind === "hdd");
  if (disks.length > 0) {
    const rates = disks.map((d) => d.workload?.ratedTbPerYear ?? null);
    if (rates.some((r) => r === null || r <= 0)) return { kind: "hdd" };
    return { kind: "hdd", ratedWorkloadTbPerYear: Math.min(...(rates as number[])) };
  }
  if (report.drives.some((d) => d.kind === "nvme" || d.kind === "ssd")) return { kind: "ssd" };
  const why = report.missing[0]?.why ?? report.drives.find((d) => d.missing.length > 0)?.missing[0]?.why ?? null;
  return {
    kind: "unknown",
    reason: why ?? "retnd could not tell which drive holds the files of the backup sets, so it cannot say how much of a yearly rating its reads use."
  };
}
