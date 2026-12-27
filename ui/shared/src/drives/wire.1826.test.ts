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
  const cell = (value: string | null, reason: string | null = null, at_least: string | null = null) => ({ value, reason, at_least });
  const cells = {
    stored_per_gb_month: cell("0.023"), per_1000_writes: cell("0"), per_1000_reads: cell(null, "no GET price"),
    per_gb_written: cell(null), per_gb_read: cell("0"), per_gb_sent_out: cell("0.09"),
    monthly_for_set: cell(null, "no price for one part", "12.40"), full_restore: cell("61.2")
  };
  const column = {
    id: "aws", kind: "provider" as const, label: "aws", currency: "USD", copies: null, places: 3, minimum_storage_days: 0,
    early_delete_charged: false, limited_by: "" as const, prices_from: "2026-12-24", source_url: null, converted: null,
    caveats: ["note"], lines: [{ item: "Storage", value: "10.50", reason: null }, { item: "Requests", value: null, reason: "x" }],
    redundancy: { copies_reason: "not stated by the provider", scheme: null, places_at_least: true, places_kind: "zones", designed_durability: null, quote: null, source_url: null },
    cells
  };
  const wireTable = {
    currency: "USD", note: "n", set: null, usage: { objects: 1, put_ops_per_month: 1, read_bytes_per_month: 1, restore_bytes: 1, restore_objects: 1, stored_bytes: 1, written_bytes_per_month: 1 },
    price_file: { collected_on: "2026-12-24", source: "shipped" as const, problem: null }, columns: [column]
  };

  it("maps every row, keeps a zero as zero and a null as missing with its reason", () => {
    const t = fromWireStorageCosts(wireTable);
    const c = t.columns[0];
    expect(t.set).toBeNull();
    expect(t.priceFile).toEqual({ collectedOn: "2026-12-24", source: "shipped", problem: null });
    expect(c.cells.perThousandWrites).toEqual({ value: 0, atLeast: null, reason: null });
    expect(c.cells.perThousandReads).toEqual({ value: null, atLeast: null, reason: "no GET price" });
    expect(c.cells.perGbWritten.value).toBeNull();
    expect(c.cells.perGbWritten.reason).toBeTruthy();
    expect(c.cells.storedPerGbMonth.value).toBe(0.023);
  });

  it("keeps what the comparison was worked out for", () => {
    expect(fromWireStorageCosts(wireTable).usage).toEqual({
      storedBytes: 1, objects: 1, writtenBytesPerMonth: 1, putOpsPerMonth: 1, readBytesPerMonth: 1, restoreBytes: 1, restoreObjects: 1
    });
  });

  it("carries at least, the copies reason, places, lines and the empty limit", () => {
    const c = fromWireStorageCosts(wireTable).columns[0];
    expect(c.cells.monthlyForSet).toEqual({ value: null, atLeast: 12.4, reason: "no price for one part" });
    expect(c.copies).toBeNull();
    expect(c.redundancy.copiesReason).toBe("not stated by the provider");
    expect(c.places).toBe(3);
    expect(c.redundancy.placesAtLeast).toBe(true);
    expect(c.limitedBy).toBeNull();
    expect(c.lines).toEqual([{ item: "Storage", value: 10.5, reason: null }, { item: "Requests", value: null, reason: "x" }]);
    expect(c.currency).toBe("USD");
  });
});

describe("the settings wire shapes (#1826, #1827)", () => {
  it("sends only the keys the operator changed", () => {
    expect(wireDrivePatch({ readEvery: "12h" })).toEqual({ read_every_seconds: 43200 });
    expect(wireStorageCostPatch({ powerPricePerKwh: null })).toEqual({ power_price_per_kwh: -1 });
    expect(wireStorageCostPatch({})).toEqual({});
  });

  it("round-trips a device", () => {
    const s = fromWireDriveSettings({
      enabled: true, read_every_seconds: 86400,
      devices: [{ path: "/dev/nvme0", type: "nvme", rated_tbw: 600, bought_for: 100, currency: "USD", bought: "2025-03-01", life_limit_months: 60, watts: 5, replacement_price: 120 }]
    });
    expect(s.configured).toBe(true);
    expect(s.readEvery).toBe("1d");
    expect(wireDrivePatch({ devices: s.devices })).toEqual({
      devices: [{ path: "/dev/nvme0", type: "nvme", rated_tbw: 600, bought_for: 100, currency: "USD", bought: "2025-03-01", life_limit_months: 60, watts: 5, replacement_price: 120 }]
    });
  });
});