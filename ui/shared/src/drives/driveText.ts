import type { DriveKind, DriveRates, DriveWorkload, DriveYearsLeft, RatingSource, DriveReading } from "./types";
import { decimalBytes, relativeAge } from "@shared/utilities/format";

export const MISSING = "missing";

export function formatYearsLeft(y: DriveYearsLeft): string {
  const mean = y.mean.toFixed(1);
  const unit = mean === "1.0" && y.sd === null ? "year" : "years";
  return y.sd === null ? mean + " " + unit : mean + " ± " + y.sd.toFixed(1) + " years";
}

export function basisSentence(basis: string): string {
  switch (basis) {
    case "weekly_writes":
      return "Rated endurance minus what was written, divided by the mean of the weekly writes. The spread is how much those weeks differ, carried through to years.";
    case "lifetime_average":
      return "Fewer than four full weeks of readings so far, so this uses the lifetime average of writes and has no spread.";
    default:
      return "Basis: " + basis + ".";
  }
}

export function ratingSentence(tbw: number, source: RatingSource | null, url: string | null): string {
  const base = "Rated for " + tbw + " TBW. ";
  if (source === "setting") return base + "Source: your setting under drives.devices.";
  if (source === "table") return base + "Source: the maker's published rating" + (url ? " (" + url + ")" : "") + ".";
  if (source === "wear") return base + "No rating is known for this drive, so it was worked out from the wear percentage the drive reports.";
  return base + "Source: " + MISSING + ".";
}

export function yearsLeftReasonSentence(reason: string | null): string | null {
  switch (reason) {
    case null:
    case "hard_disk":
    case "not_available":
      return null;
    case "no_rating":
      return "Years left: " + MISSING + ". No rated endurance is known for this drive. Add rated_tbw for it under drives.devices.";
    case "no_writes":
      return "Years left: " + MISSING + ". Nothing has been written to this drive since retnd started counting, so there is no rate to project.";
    case "not_enough_data":
      return "Years left: " + MISSING + ". There are not enough readings yet.";
    default:
      return "Years left: " + MISSING + ". Reason: " + reason + ".";
  }
}

export function workloadSentence(w: DriveWorkload): string {
  if (w.tbPerYear === null) return "The yearly workload is " + MISSING + " until there are readings to work it out from.";
  const used = w.tbPerYear.toFixed(1) + " TB a year of reads and writes together";
  return w.ratedTbPerYear === null
    ? used + ". The maker's rating is not known, so there is no rating to compare it with."
    : used + ", against a rating of " + w.ratedTbPerYear + " TB a year.";
}

export function formatTerabytes(bytes: number | null): string {
  if (bytes === null) return MISSING;
  if (bytes === 0) return "0 TB";
  const tb = bytes / 1e12;
  return (tb < 1 ? tb.toFixed(2) : tb.toFixed(1)) + " TB";
}

export function formatCount(n: number | null): string {
  if (n === null) return MISSING;
  if (n >= 1e9) return (n / 1e9).toFixed(1) + " billion";
  if (n >= 1e6) return (n / 1e6).toFixed(1) + " million";
  return Math.round(n).toLocaleString("en-US");
}

export function formatRate(bytesPerSecond: number | null): string {
  if (bytesPerSecond === null) return MISSING;
  if (bytesPerSecond >= 1e9) return (bytesPerSecond / 1e9).toFixed(1) + " GB/s";
  if (bytesPerSecond >= 1e6) return (bytesPerSecond / 1e6).toFixed(1) + " MB/s";
  return (bytesPerSecond / 1e3).toFixed(0) + " kB/s";
}

export function retndShare(retnd: number | null, total: number | null): string {
  if (retnd === null || total === null || total <= 0) return MISSING;
  return Math.round((100 * retnd) / total) + "%";
}

export function ratesLine(r: DriveRates): string {
  return (
    "Now: read " + formatRate(r.readBytesPerSecond) + ", write " + formatRate(r.writeBytesPerSecond) +
    ", " + (r.readOpsPerSecond ?? MISSING) + " reads/s, " + (r.writeOpsPerSecond ?? MISSING) + " writes/s. " +
    "retnd's share: " + retndShare(r.retndReadBytesPerSecond, r.readBytesPerSecond) + " of the reads, " +
    retndShare(r.retndWriteBytesPerSecond, r.writeBytesPerSecond) + " of the writes."
  );
}

const KIND_LABEL: Record<DriveKind, string> = {
  nvme: "NVMe",
  ssd: "SSD",
  hdd: "Hard disk",
  virtual: "Virtual disk",
  network: "Network share",
  unknown: "Unknown kind"
};

export const driveKindLabel = (k: DriveKind): string => KIND_LABEL[k];

export function formatSize(bytes: number | null): string {
  if (bytes === null) return MISSING;
  return bytes >= 1e12 ? (bytes / 1e12).toFixed(bytes % 1e12 === 0 ? 0 : 1) + " TB" : Math.round(bytes / 1e9) + " GB";
}
export function retndTotalsLine(d: Pick<DriveReading, "readBytes" | "writtenBytes" | "retndReadBytes" | "retndWrittenBytes" | "retndCountedSince">): string {
  if (d.retndCountedSince === null || (d.retndReadBytes === null && d.retndWrittenBytes === null)) {
    return "retnd's own reads and writes on this drive: " + MISSING + ", retnd has not counted any for it yet.";
  }
  const part = (own: number | null, all: number | null) =>
    own === null ? MISSING : decimalBytes(own) + (retndShare(own, all) === MISSING ? "" : " (" + retndShare(own, all) + " of the lifetime total)");
  return (
    "Since " + d.retndCountedSince.slice(0, 10) + " retnd itself read " + part(d.retndReadBytes, d.readBytes) +
    " and wrote " + part(d.retndWrittenBytes, d.writtenBytes) + " on this drive."
  );
}

export function readingAgeLine(readAt: string | null, lastGoodReadAt: string | null, now = Date.now()): { text: string; failed: boolean } | null {
  if (!readAt && !lastGoodReadAt) return null;
  if (!lastGoodReadAt) return { text: "No reading has worked yet, so these figures are missing.", failed: true };
  const failed = readAt !== null && new Date(readAt).getTime() > new Date(lastGoodReadAt).getTime();
  if (!failed) return { text: "Reading taken " + relativeAge(lastGoodReadAt, now) + ".", failed: false };
  return {
    text: "The last attempt, " + relativeAge(readAt, now) + ", did not give a reading, so these figures are from " + relativeAge(lastGoodReadAt, now) + ".",
    failed: true
  };
}
