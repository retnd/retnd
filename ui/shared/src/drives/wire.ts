import type {
  CostCell, CostColumn, CostRowKey, DriveDeviceSetting, DriveHealth, DriveKind, DriveMissing, DriveReading,
  DriveSettings, DriveSettingsPatch, DrivesReport, StorageCostSettings, StorageCostSettingsPatch, StorageCostTable
} from "./types";
import { COST_ROWS } from "./types";

interface WireMissing { what: string; why: string; allow?: string | null }
interface WireDrive {
  id: string; path: string; model: string; kind: DriveKind; size_bytes?: number | null; sets?: string[];
  read_bytes?: number | null; written_bytes?: number | null; read_ops?: number | null; write_ops?: number | null;
  rates?: {
    read_bps?: number | null; write_bps?: number | null; read_ops_ps?: number | null; write_ops_ps?: number | null;
    retnd_read_bps?: number | null; retnd_write_bps?: number | null;
  } | null;
  wear_percent?: number | null; power_on_days?: number | null; temperature_c?: number | null; health?: DriveHealth;
  rating_tbw?: number | null; rating_source?: string | null;
  years_left?: { mean: number; sd?: number | null; basis: string } | null;
  workload?: { tb_per_year: number; rated_tb_per_year?: number | null } | null;
  warnings?: string[]; missing?: WireMissing[];
}
export interface WireDrivesResponse { enabled: boolean; read_at?: string | null; drives?: WireDrive[]; missing?: WireMissing[] }

const n = (v: number | null | undefined): number | null => v ?? null;
const fromMissing = (m: WireMissing): DriveMissing => ({ what: m.what, why: m.why, allow: m.allow ?? null });

const fromDrive = (d: WireDrive): DriveReading => ({
  id: d.id, path: d.path, model: d.model, kind: d.kind, sizeBytes: n(d.size_bytes), sets: d.sets ?? [],
  readBytes: n(d.read_bytes), writtenBytes: n(d.written_bytes), readOps: n(d.read_ops), writeOps: n(d.write_ops),
  rates: d.rates
    ? {
        readBytesPerSecond: n(d.rates.read_bps), writeBytesPerSecond: n(d.rates.write_bps),
        readOpsPerSecond: n(d.rates.read_ops_ps), writeOpsPerSecond: n(d.rates.write_ops_ps),
        retndReadBytesPerSecond: n(d.rates.retnd_read_bps), retndWriteBytesPerSecond: n(d.rates.retnd_write_bps)
      }
    : null,
  wearPercent: n(d.wear_percent), powerOnDays: n(d.power_on_days), temperatureC: n(d.temperature_c),
  health: d.health ?? "unknown", ratingTbw: n(d.rating_tbw), ratingSource: d.rating_source ?? null,
  yearsLeft: d.years_left ? { mean: d.years_left.mean, sd: n(d.years_left.sd), basis: d.years_left.basis } : null,
  workload: d.workload ? { tbPerYear: d.workload.tb_per_year, ratedTbPerYear: n(d.workload.rated_tb_per_year) } : null,
  warnings: d.warnings ?? [], missing: (d.missing ?? []).map(fromMissing)
});

export const fromWireDrives = (r: WireDrivesResponse): DrivesReport => ({
  enabled: r.enabled, readAt: r.read_at ?? null, drives: (r.drives ?? []).map(fromDrive), missing: (r.missing ?? []).map(fromMissing)
});

interface WireCell { value?: number | null; reason?: string | null }
interface WireColumn {
  id: string; kind: "drive" | "provider"; label: string; copies?: number | null; places?: number | null;
  minimum_storage_days?: number | null; early_delete_charged?: boolean | null; limited_by?: "writes" | "age" | null;
  cells: Record<string, WireCell>;
}
export interface WireStorageCostsResponse {
  set?: string | null; currency: string; price_file: { collected_on?: string | null; source: "shipped" | "custom" }; columns: WireColumn[];
}

const WIRE_ROW: Record<CostRowKey, string> = {
  storedPerGbMonth: "stored_per_gb_month", perThousandWrites: "per_1000_writes", perThousandReads: "per_1000_reads",
  perGbWritten: "per_gb_written", perGbReadBack: "per_gb_read", perGbSentOut: "per_gb_sent_out",
  monthlyForSet: "monthly_for_set", fullRestore: "full_restore"
};

const fromCell = (c: WireCell | undefined): CostCell =>
  c && c.value !== null && c.value !== undefined
    ? { value: c.value, reason: null }
    : { value: null, reason: c?.reason ?? "the server gave no reason" };

const fromColumn = (c: WireColumn): CostColumn => ({
  id: c.id, kind: c.kind, label: c.label, copies: n(c.copies), places: n(c.places),
  minimumStorageDays: n(c.minimum_storage_days), earlyDeleteCharged: c.early_delete_charged ?? null, limitedBy: c.limited_by ?? null,
  cells: Object.fromEntries(COST_ROWS.map((k) => [k, fromCell(c.cells[WIRE_ROW[k]])])) as Record<CostRowKey, CostCell>
});

export const fromWireStorageCosts = (r: WireStorageCostsResponse): StorageCostTable => ({
  set: r.set ?? null, currency: r.currency,
  priceFile: { collectedOn: r.price_file.collected_on ?? null, source: r.price_file.source },
  columns: r.columns.map(fromColumn)
});

interface WireDevice {
  path: string; rated_tbw?: number | null; price?: number | null; currency?: string; bought?: string | null;
  life_limit_months?: number | null; watts?: number | null;
}
export interface WireDriveSettingsResponse { configured: boolean; read_every: string; devices: WireDevice[] }

const fromDevice = (d: WireDevice): DriveDeviceSetting => ({
  path: d.path, ratedTbw: n(d.rated_tbw), price: n(d.price), currency: d.currency ?? "", bought: d.bought ?? null,
  lifeLimitMonths: n(d.life_limit_months), watts: n(d.watts)
});
const toDevice = (d: DriveDeviceSetting): WireDevice => ({
  path: d.path, rated_tbw: d.ratedTbw, price: d.price, currency: d.currency, bought: d.bought,
  life_limit_months: d.lifeLimitMonths, watts: d.watts
});

export const fromWireDriveSettings = (r: WireDriveSettingsResponse): DriveSettings => ({
  configured: r.configured, readEvery: r.read_every, devices: r.devices.map(fromDevice)
});
export const wireDrivePatch = (p: DriveSettingsPatch): Record<string, unknown> => ({
  ...(p.readEvery !== undefined ? { read_every: p.readEvery } : {}),
  ...(p.devices !== undefined ? { devices: p.devices.map(toDevice) } : {})
});

export interface WireStorageCostSettingsResponse {
  configured: boolean; power_price_per_kwh?: number | null; currency: string; host_share_per_month?: number | null;
  compare: string[]; price_file: string; available_providers: Array<{ id: string; label: string }>;
}
export const fromWireStorageCostSettings = (r: WireStorageCostSettingsResponse): StorageCostSettings => ({
  configured: r.configured, powerPricePerKwh: n(r.power_price_per_kwh), currency: r.currency,
  hostSharePerMonth: n(r.host_share_per_month), compare: r.compare, priceFile: r.price_file, availableProviders: r.available_providers
});
export const wireStorageCostPatch = (p: StorageCostSettingsPatch): Record<string, unknown> => ({
  ...(p.powerPricePerKwh !== undefined ? { power_price_per_kwh: p.powerPricePerKwh } : {}),
  ...(p.currency !== undefined ? { currency: p.currency } : {}),
  ...(p.hostSharePerMonth !== undefined ? { host_share_per_month: p.hostSharePerMonth } : {}),
  ...(p.compare !== undefined ? { compare: p.compare } : {}),
  ...(p.priceFile !== undefined ? { price_file: p.priceFile } : {})
});
