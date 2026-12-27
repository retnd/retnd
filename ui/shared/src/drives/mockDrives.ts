import type { RetndApi } from "@shared/api/contracts";
import { COST_ROWS } from "./types";
import type {
  CostCell, CostColumn, CostLine, CostRedundancy, CostRowKey, DriveDeviceSetting, DriveReading, DriveSettings, DrivesReport,
  StorageCostSettings, StorageCostTable
} from "./types";

export const DRIVES_SCENARIOS = ["drives-no-smartctl", "drives-off", "drives-missing", "drives-warning", "drives-stale", "costs-custom-file", "costs-empty"] as const;

const PROVIDERS: Record<string, { label: string; places: number | null; placesKind: string | null; minDays: number; early: boolean; prices: Record<CostRowKey, number> }> = {
  "aws/standard/us-east-1": {
    label: "AWS S3 Standard, us-east-1", places: 3, placesKind: "zones", minDays: 0, early: false,
    prices: { storedPerGbMonth: 0.023, perThousandWrites: 0.005, perThousandReads: 0.0004, perGbWritten: 0, perGbReadBack: 0, perGbSentOut: 0.09, monthlyForSet: 21.51, fullRestore: 61.2 }
  },
  "backblaze/b2": {
    label: "Backblaze B2", places: null, placesKind: null, minDays: 0, early: false,
    prices: { storedPerGbMonth: 0.006, perThousandWrites: 0.004, perThousandReads: 0.0004, perGbWritten: 0, perGbReadBack: 0.01, perGbSentOut: 0.01, monthlyForSet: 6.88, fullRestore: 11.4 }
  },
  "cloudflare/r2": {
    label: "Cloudflare R2 Standard", places: null, placesKind: null, minDays: 0, early: false,
    prices: { storedPerGbMonth: 0.015, perThousandWrites: 0.0045, perThousandReads: 0.00036, perGbWritten: 0, perGbReadBack: 0, perGbSentOut: 0, monthlyForSet: 14.85, fullRestore: 0 }
  },
  "wasabi/standard/us-east-1": {
    label: "Wasabi, North America", places: null, placesKind: null, minDays: 90, early: true,
    prices: { storedPerGbMonth: 0.0069, perThousandWrites: 0, perThousandReads: 0, perGbWritten: 0, perGbReadBack: 0, perGbSentOut: 0, monthlyForSet: 7.99, fullRestore: 0 }
  },
  "azure/hot-lrs/eastus": {
    label: "Azure Hot LRS, eastus", places: 1, placesKind: "data center", minDays: 0, early: false,
    prices: { storedPerGbMonth: 0.0184, perThousandWrites: 0.065, perThousandReads: 0.0052, perGbWritten: 0, perGbReadBack: 0, perGbSentOut: 0.087, monthlyForSet: 19.46, fullRestore: 52.1 }
  },
  "google/standard/us-central1": {
    label: "Google Standard, us-central1", places: 1, placesKind: "region", minDays: 0, early: false,
    prices: { storedPerGbMonth: 0.02, perThousandWrites: 0.005, perThousandReads: 0.0004, perGbWritten: 0, perGbReadBack: 0, perGbSentOut: 0.12, monthlyForSet: 18.57, fullRestore: 70.4 }
  }
};

const noCell = (reason: string): CostCell => ({ value: null, atLeast: null, reason });
const cell = (value: number): CostCell => ({ value, atLeast: null, reason: null });
const noRedundancy: CostRedundancy = {
  copiesReason: null, scheme: null, placesAtLeast: null, placesKind: null, designedDurability: null, quote: null, sourceUrl: null
};

const line = (item: string, value: number | null, reason: string): CostLine => ({ item, value, reason: value === null ? reason : null });
const totalOf = (lines: CostLine[], per = 1): CostCell => {
  const unknown = lines.filter((l) => l.value === null);
  const sum = lines.reduce((s, l) => s + (l.value ?? 0), 0) / per;
  if (unknown.length === 0) return cell(sum);
  return { value: null, atLeast: sum > 0 ? sum : null, reason: unknown.map((l) => l.item + ": " + l.reason).join("; ") };
};
const NO_PRICE = "neither the replacement price nor the price paid is entered, set drives.devices[].replacement_price (or drives.devices[].price) for this drive";

const missingAll = (reason: string): Record<CostRowKey, CostCell> =>
  Object.fromEntries(COST_ROWS.map((k) => [k, noCell(reason)])) as Record<CostRowKey, CostCell>;

const defaultDrives = (): DriveReading[] => [
  {
    id: "nvme0", path: "/dev/nvme0", model: "Samsung 990 PRO 1TB", kind: "nvme", sizeBytes: 1e12,
    sets: ["production/postgres-primary", "production/auth-config"],
    readBytes: 48.2e12, writtenBytes: 31.4e12, readOps: 1.2e9, writeOps: 0.9e9,
    rates: { readBytesPerSecond: 12e6, writeBytesPerSecond: 3e6, readOpsPerSecond: 150, writeOpsPerSecond: 40, retndReadBytesPerSecond: 0.5e6, retndWriteBytesPerSecond: 1e6 },
    retndReadBytes: 2e11, retndWrittenBytes: 5e11, retndCountedSince: "2026-12-01T00:00:00Z",
    wearPercent: 5, powerOnDays: 412, temperatureC: 41, health: "passed",
    ratingTbw: 600, ratingSource: "table", ratingSourceUrl: "https://example.com/990pro-datasheet",
    yearsLeftReason: null,
    yearsLeft: { mean: 6.2, sd: 1.1, basis: "weekly_writes", weeks: 12 }, workload: null, warnings: [], missing: []
  },
  {
    id: "sda", path: "/dev/sda", model: "Crucial MX500 500GB", kind: "ssd", sizeBytes: 5e11,
    sets: ["production/billing-mysql"],
    readBytes: 9.1e12, writtenBytes: 4.4e12, readOps: 210e6, writeOps: 120e6,
    rates: { readBytesPerSecond: 2e6, writeBytesPerSecond: 1e6, readOpsPerSecond: 20, writeOpsPerSecond: 8, retndReadBytesPerSecond: 0.2e6, retndWriteBytesPerSecond: 0.5e6 },
    retndReadBytes: 4e10, retndWrittenBytes: 9e10, retndCountedSince: "2026-12-01T00:00:00Z",
    wearPercent: 2, powerOnDays: 19, temperatureC: 36, health: "passed",
    ratingTbw: 180, ratingSource: "setting", ratingSourceUrl: null,
    yearsLeftReason: null,
    yearsLeft: { mean: 3.4, sd: null, basis: "lifetime_average", weeks: 2 }, workload: null, warnings: [], missing: []
  },
  {
    id: "sdb", path: "/dev/sdb", model: "WDC WD80EFAX 8TB", kind: "hdd", sizeBytes: 8e12,
    sets: ["production/legacy-redis"],
    readBytes: 190e12, writtenBytes: 60e12, readOps: 3.1e9, writeOps: 0.6e9,
    rates: { readBytesPerSecond: 20e6, writeBytesPerSecond: 2e6, readOpsPerSecond: 90, writeOpsPerSecond: 10, retndReadBytesPerSecond: 18e6, retndWriteBytesPerSecond: 1e6 },
    retndReadBytes: 6e12, retndWrittenBytes: 1e12, retndCountedSince: "2026-12-10T00:00:00Z",
    wearPercent: null, powerOnDays: 1320, temperatureC: 33, health: "passed",
    ratingTbw: null, ratingSource: null, ratingSourceUrl: null,
    yearsLeftReason: "hard_disk",
    yearsLeft: null, workload: { tbPerYear: 38.4, ratedTbPerYear: 180 }, warnings: [], missing: []
  },
  {
    id: "vda", path: "/dev/vda", model: "QEMU HARDDISK", kind: "virtual", sizeBytes: 2e11,
    sets: [],
    readBytes: null, writtenBytes: null, readOps: null, writeOps: null, rates: null,
    retndReadBytes: null, retndWrittenBytes: null, retndCountedSince: null,
    wearPercent: null, powerOnDays: null, temperatureC: null, health: "unknown",
    ratingTbw: null, ratingSource: null, ratingSourceUrl: null, yearsLeft: null, yearsLeftReason: "not_available", workload: null, warnings: [],
    missing: [{ what: "SMART readings", why: "A virtual disk does not report the drive underneath it.", allow: null }]
  }
];

const reportFor = (scenario: string): DrivesReport => {
  if (scenario === "drives-no-smartctl") {
    return {
      enabled: true, reader: "none", readAt: null, drives: [],
      missing: [{ what: "smartctl", why: "smartctl is not in this image, so no drive can be read.", allow: "Mount a smartctl binary and pass the device in." }]
    };
  }
  if (scenario === "drives-off") {
    return {
      enabled: false, reader: "none", readAt: null, drives: [],
      missing: [{ what: "Drive readings", why: "Drives are not switched on.", allow: "List the devices under drives.devices in config.yaml, or add them in Settings." }]
    };
  }
  const drives = defaultDrives();
  if (scenario === "drives-missing") {
    const nvme = drives[0];
    Object.assign(nvme, {
      readBytes: null, writtenBytes: null, readOps: null, writeOps: null, wearPercent: null, powerOnDays: null,
      temperatureC: null, health: "unknown", yearsLeft: null, yearsLeftReason: "no_rating", ratingTbw: null, ratingSource: null, ratingSourceUrl: null,
      missing: [{
        what: "SMART readings", why: "The container cannot see /dev/nvme0.",
        allow: "Run the container with --device /dev/nvme0 and list the device under drives.devices."
      }]
    });
  }
  if (scenario === "drives-warning") {
    drives[0].yearsLeft = { mean: 0.8, sd: 0.3, basis: "weekly_writes", weeks: 12 };
    drives[0].warnings = [{ code: "years_left_under_one", message: "Less than a year left at the rate this drive is written." }];
  }
  const lastGoodReadAt = scenario === "drives-stale" ? "2026-11-20T06:00:00Z" : "2026-12-24T06:00:00Z";
  return { enabled: true, reader: "smartctl", readAt: "2026-12-24T06:00:00Z", drives: drives.map((d) => ({ ...d, lastGoodReadAt })), missing: [] };
};

const defaultDriveSettings = (scenario: string): DriveSettings =>
  scenario === "drives-off"
    ? { configured: false, readEvery: "24h", devices: [] }
    : {
        configured: true, readEvery: "24h",
        devices: [{ path: "/dev/nvme0", type: "", ratedTbw: 600, boughtFor: 100, replacementPrice: 120, currency: "USD", bought: "2025-03-01", lifeLimitMonths: 60, watts: 5 }]
      };

const defaultCostSettings = (): StorageCostSettings => ({
  configured: true, powerPricePerKwh: 0.15, currency: "USD", hostSharePerMonth: 0,
  compare: ["aws/standard/us-east-1", "backblaze/b2", "cloudflare/r2"], priceFile: "",
  availableProviders: Object.entries(PROVIDERS).map(([id, p]) => ({ id, label: p.label }))
});

export function createMockDrives(scenario: string, setIds: () => string[]) {
  const driveSettings = defaultDriveSettings(scenario);
  const costSettings = defaultCostSettings();
  if (scenario === "costs-custom-file") costSettings.priceFile = "/etc/retnd/prices.json";
  if (scenario === "costs-empty") costSettings.compare = [];
  const delay = <T>(v: T): Promise<T> => Promise.resolve(structuredClone(v));

  const costsFor = (set: string | undefined): StorageCostTable => {
    const scale = set === undefined ? 1 : 0.2 + 0.1 * (setIds().indexOf(set) + 1);
    const drives = reportFor(scenario).drives.filter((d) => d.kind === "nvme" || d.kind === "hdd");
    const base = { currency: costSettings.currency, minimumStorageDays: null, earlyDeleteCharged: false, pricesFrom: null, sourceUrl: null, converted: null, lines: [] };
    const setting = driveSettings.devices.find((d) => d.path === "/dev/nvme0");
    const price = setting?.replacementPrice ?? setting?.boughtFor ?? null;
    const watts = setting?.watts ?? null;
    const kwh = costSettings.powerPricePerKwh;
    const powerReason = [
      watts === null ? "the watts are not entered, set drives.devices[].watts for this drive" : null,
      kwh === null ? "the price of power is not entered, set storage_costs.power_price_per_kwh" : null
    ].filter((r) => r !== null).join(" and ");
    const replacing = line("Replacing the drive, spread over its life (charged to writes)", price === null ? null : price * 0.0175 * scale, NO_PRICE);
    const power = line("Power", watts === null || kwh === null ? null : (watts / 1000) * 730.5 * kwh * scale, powerReason);
    const perGbWritten = price === null ? noCell(NO_PRICE) : cell(price / 600_000);
    const driveColumns: CostColumn[] = scenario === "costs-empty" ? [] : drives.map((d) =>
      d.kind === "nvme"
        ? {
            ...base, id: d.id, kind: "drive", label: d.model + " (" + d.path + ")", copies: 1, places: 1, limitedBy: "writes",
            caveats: ["One copy in one place.", ...(price !== null && setting?.replacementPrice === null ? ["the replacement price is not entered, so the price paid is used"] : [])],
            redundancy: noRedundancy, lines: [replacing, power],
            cells: {
              storedPerGbMonth: totalOf([power], 1000 * scale), perThousandWrites: price === null ? noCell(NO_PRICE) : cell(price / 24_000), perThousandReads: cell(0),
              perGbWritten, perGbReadBack: cell(0), perGbSentOut: noCell("a drive at home has no egress price"),
              monthlyForSet: totalOf([replacing, power]), fullRestore: cell(0)
            }
          }
        : {
            ...base, id: d.id, kind: "drive", label: d.model + " (" + d.path + ")", copies: 1, places: 1, limitedBy: "age",
            caveats: [], redundancy: noRedundancy,
            lines: [line("Replacing the drive, spread over its life", null, "no price has been entered for this drive"), line("Power", 0.6, "")],
            cells: { ...missingAll("no price has been entered for this drive"), storedPerGbMonth: { value: null, atLeast: 0.000075, reason: "no price has been entered for this drive" }, monthlyForSet: { value: null, atLeast: 0.6, reason: "no price has been entered for this drive" } }
          }
    );
    const providerColumns: CostColumn[] = costSettings.compare.flatMap((id) => {
      const p = PROVIDERS[id];
      if (!p) return [];
      const cells = Object.fromEntries(COST_ROWS.map((k) => [k, cell(k === "monthlyForSet" ? +(p.prices[k] * scale).toFixed(2) : p.prices[k])])) as Record<CostRowKey, CostCell>;
      return [{
        ...base, id, kind: "provider" as const, label: id, copies: null, places: p.places,
        minimumStorageDays: p.minDays, earlyDeleteCharged: p.early, limitedBy: null, pricesFrom: "2026-12-24",
        sourceUrl: "https://example.com/prices", caveats: [],
        lines: [{ item: "Storage", value: p.prices.monthlyForSet * scale * 0.9, reason: null }, { item: "Requests", value: p.prices.monthlyForSet * scale * 0.1, reason: null }],
        redundancy: {
          copiesReason: "not stated by the provider", scheme: p.places === null ? null : "stored across several zones", placesAtLeast: p.places === null ? null : true,
          placesKind: p.placesKind, designedDurability: "99.999999999%", quote: "designed for 99.999999999% durability", sourceUrl: "https://example.com/durability"
        },
        cells
      }];
    });
    return {
      set: set ?? null, currency: costSettings.currency, note: "An estimate: taxes and discounts are left out.",
      usage: {
        storedBytes: 1.2e12, objects: 48_000, writtenBytesPerMonth: 90e9, putOpsPerMonth: 3_000,
        readBytesPerMonth: 0, restoreBytes: 1.2e12, restoreObjects: 48_000
      },
      priceFile: { collectedOn: "2026-12-24", source: costSettings.priceFile === "" ? "shipped" : "custom", problem: null },
      columns: [...driveColumns, ...providerColumns]
    };
  };

  return {
    getDrives: () => delay(reportFor(scenario)),
    getStorageCosts: (set?: string) => delay(costsFor(set)),
    getDriveSettings: () => delay(driveSettings),
    patchDriveSettings: (patch) => {
      driveSettings.configured = true;
      if (patch.readEvery !== undefined) driveSettings.readEvery = patch.readEvery;
      if (patch.devices !== undefined) driveSettings.devices = patch.devices as DriveDeviceSetting[];
      return delay(driveSettings);
    },
    getStorageCostSettings: () => delay(costSettings),
    patchStorageCostSettings: (patch) => {
      costSettings.configured = true;
      if (patch.powerPricePerKwh !== undefined) costSettings.powerPricePerKwh = patch.powerPricePerKwh;
      if (patch.currency !== undefined) costSettings.currency = patch.currency;
      if (patch.hostSharePerMonth !== undefined) costSettings.hostSharePerMonth = patch.hostSharePerMonth;
      if (patch.compare !== undefined) costSettings.compare = patch.compare;
      if (patch.priceFile !== undefined) costSettings.priceFile = patch.priceFile;
      return delay(costSettings);
    }
  } satisfies Pick<RetndApi, "getDrives" | "getStorageCosts" | "getDriveSettings" | "patchDriveSettings" | "getStorageCostSettings" | "patchStorageCostSettings">;
}