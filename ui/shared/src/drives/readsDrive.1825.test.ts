import { describe, expect, it } from "vitest";
import { driveForReads } from "./readsDrive";
import type { DriveReading, DrivesReport } from "./types";

const hdd = (id: string, rated: number | null): DriveReading =>
  ({ id, kind: "hdd", missing: [], workload: rated === null ? null : { tbPerYear: 1, ratedTbPerYear: rated } }) as unknown as DriveReading;

const report = (drives: DriveReading[]): DrivesReport => ({ enabled: true, reader: "smartctl", readAt: null, drives, missing: [] });

describe("the hard disk the yearly line is built on (#1825, N6)", () => {
  it("takes the lowest rating of all the hard disks, not the first", () => {
    expect(driveForReads(report([hdd("sda", 550), hdd("sdb", 180)]))).toEqual({ kind: "hdd", ratedWorkloadTbPerYear: 180 });
  });

  it("says the rating is missing when any hard disk has none", () => {
    expect(driveForReads(report([hdd("sda", 550), hdd("sdb", null)]))).toEqual({ kind: "hdd" });
  });
});
