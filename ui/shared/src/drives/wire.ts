import type {
  CostCell, CostColumn, CostRowKey, DriveDeviceSetting, DriveMissing, DriveReading,
  DriveSettings, DriveSettingsPatch, DrivesReport, StorageCostSettings, StorageCostSettingsPatch, StorageCostTable
} from "./types";
import { COST_ROWS } from "./types";
import { formatCadence, parseCadence } from "../assurance/duration";
import type {
  WireDrive, WireDriveDeviceSetting, WireDriveMissing, WireDrivesSettings, WireUpdateDrivesSettingsRequest, WireDrivesResponse, WireStorageCostCell, WireStorageCostCells, WireStorageCostColumn,
  WireStorageCostSettings, WireStorageCostsResponse, WireUpdateStorageCostSettingsRequest
} from "@shared/api/generated/contract";

const n = (v: number | null | undefined): number | null => v ?? null;
const fromMissing = (m: WireDriveMissing): DriveMissing => ({ what: m.what ?? "", why: m.why ?? "", allow: m.allow ?? null });

const fromDrive = (d: WireDrive): DriveReading => ({
  id: d.id ?? "", path: d.path ?? "", model: d.model ?? "", kind: d.kind ?? "unknown", sizeBytes: n(d.size_bytes), sets: d.sets ?? [],
  readBytes: n(d.read_bytes), writtenBytes: n(d.written_bytes), readOps: n(d.read_ops), writeOps: n(d.write_ops),
  rates: d.rates
    ? {
        readBytesPerSecond: n(d.rates.read_bps), writeBytesPerSecond: n(d.rates.write_bps),
        readOpsPerSecond: n(d.rates.read_ops_ps), writeOpsPerSecond: n(d.rates.write_ops_ps),
        retndReadBytesPerSecond: n(d.rates.retnd_read_bps), retndWriteBytesPerSecond: n(d.rates.retnd_write_bps)
      }
    : null,
  retndReadBytes: n(d.retnd_read_bytes), retndWrittenBytes: n(d.retnd_written_bytes), retndCountedSince: d.retnd_counted_since ?? null,
  wearPercent: n(d.wear_used), powerOnDays: n(d.power_on_days), temperatureC: n(d.temperature_c),
  health: d.health ?? "unknown", ratingTbw: n(d.rating_tbw), ratingSource: d.rating_source ?? null, ratingSourceUrl: d.rating_source_url ?? null,
  yearsLeft: d.years_left && d.years_left.mean !== undefined
    ? { mean: d.years_left.mean, sd: n(d.years_left.sd), basis: d.years_left.basis ?? "", weeks: d.years_left.weeks ?? 0 }
    : null,
  yearsLeftReason: d.years_left_reason ?? null,
  workload: d.workload ? { tbPerYear: n(d.workload.tb_per_year), ratedTbPerYear: n(d.workload.rated_tb_per_year) } : null,
  warnings: (d.warnings ?? []).map((w) => ({ code: w.code ?? "", message: w.message ?? "" })),
  missing: (d.missing ?? []).map(fromMissing),
  lastGoodReadAt: "last_good_read_at" in d ? d.last_good_read_at ?? null : undefined
});

export const fromWireDrives = (r: WireDrivesResponse): DrivesReport => ({
  enabled: r.enabled ?? false, reader: r.reader ?? "none", readAt: r.read_at ?? null,
  drives: (r.drives ?? []).map(fromDrive), missing: (r.missing ?? []).map(fromMissing)
});

const WIRE_ROW: Record<CostRowKey, keyof WireStorageCostCells> = {
  storedPerGbMonth: "stored_per_gb_month", perThousandWrites: "per_1000_writes", perThousandReads: "per_1000_reads",
  perGbWritten: "per_gb_written", perGbReadBack: "per_gb_read", perGbSentOut: "per_gb_sent_out",
  monthlyForSet: "monthly_for_set", fullRestore: "full_restore"
};

const dec = (s: string | null | undefined): number | null => (s === null || s === undefined || s === "" ? null : Number(s));

const fromCell = (c: WireStorageCostCell | undefined): CostCell => {
  const value = dec(c?.value);
  return {
    value, atLeast: dec(c?.at_least),
    reason: value === null ? c?.reason ?? "the server gave no reason" : null
  };
};

const fromColumn = (c: WireStorageCostColumn): CostColumn => ({
  id: c.id, kind: c.kind, label: c.label, currency: c.currency, copies: n(c.copies), places: n(c.places),
  minimumStorageDays: n(c.minimum_storage_days), earlyDeleteCharged: c.early_delete_charged, limitedBy: c.limited_by === "writes" || c.limited_by === "age" ? c.limited_by : null,
  pricesFrom: c.prices_from ?? null, sourceUrl: c.source_url ?? null, converted: c.converted ?? null, caveats: c.caveats ?? [],
  lines: (c.lines ?? []).map((l) => ({ item: l.item, value: dec(l.value), reason: l.reason ?? null })),
  redundancy: {
    copiesReason: c.redundancy?.copies_reason ?? null, scheme: c.redundancy?.scheme ?? null,
    placesAtLeast: c.redundancy?.places_at_least ?? null, placesKind: c.redundancy?.places_kind ?? null,
    designedDurability: c.redundancy?.designed_durability ?? null, quote: c.redundancy?.quote ?? null, sourceUrl: c.redundancy?.source_url ?? null
  },
  cells: Object.fromEntries(COST_ROWS.map((k) => [k, fromCell(c.cells[WIRE_ROW[k]])])) as Record<CostRowKey, CostCell>
});

export const fromWireStorageCosts = (r: WireStorageCostsResponse): StorageCostTable => ({
  set: r.set ?? null, currency: r.currency, note: r.note,
  usage: {
    storedBytes: r.usage.stored_bytes, objects: r.usage.objects, writtenBytesPerMonth: r.usage.written_bytes_per_month,
    putOpsPerMonth: r.usage.put_ops_per_month, readBytesPerMonth: r.usage.read_bytes_per_month,
    restoreBytes: r.usage.restore_bytes, restoreObjects: r.usage.restore_objects
  },
  priceFile: { collectedOn: r.price_file.collected_on || null, source: r.price_file.source, problem: r.price_file.problem ?? null },
  columns: r.columns.map(fromColumn)
});

const fromDevice = (d: WireDriveDeviceSetting): DriveDeviceSetting => ({
  path: d.path ?? "", type: d.type ?? "", ratedTbw: n(d.rated_tbw), boughtFor: n(d.bought_for), replacementPrice: n(d.replacement_price), currency: d.currency ?? "",
  bought: d.bought ? d.bought : null, lifeLimitMonths: n(d.life_limit_months), watts: n(d.watts)
});
const toDevice = (d: DriveDeviceSetting): WireDriveDeviceSetting => ({
  path: d.path, type: d.type, rated_tbw: d.ratedTbw, bought_for: d.boughtFor, replacement_price: d.replacementPrice, currency: d.currency, bought: d.bought ?? "",
  life_limit_months: d.lifeLimitMonths, watts: d.watts
});

export const fromWireDriveSettings = (r: WireDrivesSettings): DriveSettings => ({
  configured: r.enabled ?? false, readEvery: formatCadence(r.read_every_seconds ?? 0), devices: (r.devices ?? []).map(fromDevice)
});

export const wireDrivePatch = (p: DriveSettingsPatch): WireUpdateDrivesSettingsRequest => ({
  ...(p.readEvery !== undefined && parseCadence(p.readEvery) !== null ? { read_every_seconds: parseCadence(p.readEvery) as number } : {}),
  ...(p.devices !== undefined ? { devices: p.devices.map(toDevice) } : {})
});

export const fromWireStorageCostSettings = (r: WireStorageCostSettings): StorageCostSettings => ({
  configured: true, powerPricePerKwh: n(r.power_price_per_kwh), currency: r.currency,
  hostSharePerMonth: n(r.host_share_per_month), compare: r.compare, priceFile: r.price_file ?? "",
  availableProviders: r.available_providers.map((p) => ({ id: p.id, label: p.label }))
});

export const wireStorageCostPatch = (p: StorageCostSettingsPatch): WireUpdateStorageCostSettingsRequest => ({
  ...(p.powerPricePerKwh !== undefined ? { power_price_per_kwh: p.powerPricePerKwh ?? -1 } : {}),
  ...(p.currency !== undefined ? { currency: p.currency } : {}),
  ...(p.hostSharePerMonth !== undefined ? { host_share_per_month: p.hostSharePerMonth ?? -1 } : {}),
  ...(p.compare !== undefined ? { compare: p.compare } : {}),
  ...(p.priceFile !== undefined ? { price_file: p.priceFile } : {})
});