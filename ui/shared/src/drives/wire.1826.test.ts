import { describe, expect, it } from "vitest";
import {
  fromWireDriveSettings, fromWireDrives, fromWireStorageCosts, wireDrivePatch, wireStorageCostPatch
} from "./wire";

describe("the drives wire shape (#1826)", () => {
  it("reads years left with and without a spread", () => {
    const r = fromWireDrives({
      enabled: true,
      drives: [
        { id: "a", path: "/dev/a", model: "A", kind: "nvme", years_left: { mean: 6.2, sd: 1.1, basis: "weekly_writes", weeks: 12 }, wear_used: 5, rating_source: "table", rating_source_url: "https://example.com", warnings: [{ code: "w", message: "m" }] },
        { id: "b", path: "/dev/b", model: "B", kind: "ssd", years_left: { mean: 3.4, sd: null, basis: "lifetime_average", weeks: 2 } },
        { id: "c", path: "/dev/c", model: "C", kind: "hdd", years_left_reason: "hard_disk", workload: { tb_per_year: 38.4, rated_tb_per_year: 180 } }
      ]
    });
    expect(r.drives[0].yearsLeft).toEqual({ mean: 6.2, sd: 1.1, basis: "weekly_writes", weeks: 12 });
    expect(r.drives[0].wearPercent).toBe(5);
    expect(r.drives[0].ratingSource).toBe("table");
    expect(r.drives[0].ratingSourceUrl).toBe("https://example.com");
    expect(r.drives[0].warnings).toEqual([{ code: "w", message: "m" }]);
    expect(r.drives[1].yearsLeft?.sd).toBeNull();
    expect(r.drives[2].yearsLeft).toBeNull();
    expect(r.drives[2].yearsLeftReason).toBe("hard_disk");
    expect(r.drives[2].workload).toEqual({ tbPerYear: 38.4, ratedTbPerYear: 180 });
  });

  it("keeps a value that is absent as null, never as zero", () => {
    const d = fromWireDrives({ enabled: true, drives: [{ id: "a", path: "/dev/a", model: "A", kind: "ssd", written_bytes: 0 }] }).drives[0];
    expect(d.writtenBytes).toBe(0);
    expect(d.readBytes).toBeNull();
    expect(d.wearPercent).toBeNull();
    expect(d.health).toBe("unknown");
    expect(d.rates).toBeNull();
  });

  it("keeps a missing share of retnd's own reads as null", () => {
    const d = fromWireDrives({ enabled: true, drives: [{ id: "a", rates: { read_bps: 5, write_bps: 1, read_ops_ps: 2, write_ops_ps: 1, retnd_read_bps: null, retnd_write_bps: null } }] }).drives[0];
    expect(d.rates?.retndReadBytesPerSecond).toBeNull();
    expect(d.rates?.readBytesPerSecond).toBe(5);
  });

  it("carries why something is missing and how to allow it", () => {
    const r = fromWireDrives({ enabled: false, reader: "none", missing: [{ what: "Drive readings", why: "off", allow: "set drives.devices" }, { what: "x", why: "y" }] });
    expect(r.missing).toEqual([
      { what: "Drive readings", why: "off", allow: "set drives.devices" },
      { what: "x", why: "y", allow: null }
    ]);
  });
});

describe("the storage costs wire shape (#1827)", () => {
  const cells = {
    stored_per_gb_month: { value: 0.023 }, per_1000_writes: { value: 0 }, per_1000_reads: { value: null, reason: "no GET price" },
    per_gb_written: {}, per_gb_read: { value: 0 }, per_gb_sent_out: { value: 0.09 }, monthly_for_set: { value: 21.51 }, full_restore: { value: 61.2 }
  };

  it("maps every row, keeps a zero as zero and a null as missing with its reason", () => {
    const t = fromWireStorageCosts({
      currency: "USD", price_file: { collected_on: "2026-12-24", source: "shipped" },
      columns: [{ id: "aws", kind: "provider", label: "aws", copies: 3, places: null, cells }]
    });
    const c = t.columns[0];
    expect(t.set).toBeNull();
    expect(t.priceFile).toEqual({ collectedOn: "2026-12-24", source: "shipped" });
    expect(c.cells.perThousandWrites).toEqual({ value: 0, reason: null });
    expect(c.cells.perThousandReads).toEqual({ value: null, reason: "no GET price" });
    expect(c.cells.perGbWritten.value).toBeNull();
    expect(c.cells.perGbWritten.reason).toBeTruthy();
    expect(c.places).toBeNull();
    expect(c.copies).toBe(3);
  });
});

describe("the settings wire shapes (#1826, #1827)", () => {
  it("sends only the keys the operator changed", () => {
    expect(wireDrivePatch({ readEvery: "12h" })).toEqual({ read_every: "12h" });
    expect(wireStorageCostPatch({ powerPricePerKwh: null })).toEqual({ power_price_per_kwh: null });
    expect(wireStorageCostPatch({})).toEqual({});
  });

  it("round-trips a device", () => {
    const s = fromWireDriveSettings({
      configured: true, read_every: "24h",
      devices: [{ path: "/dev/nvme0", rated_tbw: 600, price: 100, currency: "USD", bought: "2025-03-01", life_limit_months: 60, watts: 5 }]
    });
    expect(wireDrivePatch({ devices: s.devices })).toEqual({
      devices: [{ path: "/dev/nvme0", rated_tbw: 600, price: 100, currency: "USD", bought: "2025-03-01", life_limit_months: 60, watts: 5 }]
    });
  });
});