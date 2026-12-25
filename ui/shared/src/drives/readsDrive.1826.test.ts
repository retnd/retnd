import { describe, expect, it } from "vitest";
import { driveForReads } from "./readsDrive";
import type { DriveReading, DrivesReport } from "./types";

const drive = (over: Partial<DriveReading>): DriveReading => ({
  id: "d", path: "/dev/sda", model: "m", kind: "hdd", sizeBytes: null, sets: [], readBytes: null, writtenBytes: null, readOps: null, writeOps: null,
  rates: null, retndReadBytes: null, retndWrittenBytes: null, retndCountedSince: null, wearPercent: null, powerOnDays: null, temperatureC: null,
  health: "unknown", ratingTbw: null, ratingSource: null, ratingSourceUrl: null, yearsLeft: null, yearsLeftReason: null, workload: null,
  warnings: [], missing: [], ...over
});
const report = (drives: DriveReading[], over: Partial<DrivesReport> = {}): DrivesReport => ({
  enabled: true, reader: "smartctl", readAt: null, drives, missing: [], ...over
});

describe("the drive the reads card judges its reads against (#1826)", () => {
  it("says nothing when the drives feature is off or the call failed", () => {
    expect(driveForReads(null)).toBeUndefined();
    expect(driveForReads(report([], { enabled: false }))).toBeUndefined();
  });

  it("gives a hard disk its yearly rating", () => {
    expect(driveForReads(report([drive({ workload: { tbPerYear: 10, ratedTbPerYear: 180 } })]))).toEqual({ kind: "hdd", ratedWorkloadTbPerYear: 180 });
  });

  it("gives a hard disk without a rating no rating, never zero", () => {
    expect(driveForReads(report([drive({ workload: { tbPerYear: 10, ratedTbPerYear: null } })]))).toEqual({ kind: "hdd" });
  });

  it("calls flash ssd, so no yearly line is drawn for it", () => {
    expect(driveForReads(report([drive({ kind: "nvme" })]))).toEqual({ kind: "ssd" });
  });

  it("says why when the volume is not mapped to a drive", () => {
    expect(driveForReads(report([], { missing: [{ what: "device", why: "the volume is a network share", allow: null }] }))).toEqual({
      kind: "unknown", reason: "the volume is a network share"
    });
    expect(driveForReads(report([drive({ kind: "virtual" })]))).toMatchObject({ kind: "unknown", reason: expect.stringMatching(/cannot say/) });
  });
});
