export type DriveKind = "nvme" | "ssd" | "hdd" | "virtual" | "network" | "unknown";

export type DriveHealth = "passed" | "failing" | "unknown";

export interface DriveMissing {
  what: string;
  why: string;
  allow: string | null;
}

export interface DriveRates {
  readBytesPerSecond: number | null;
  writeBytesPerSecond: number | null;
  readOpsPerSecond: number | null;
  writeOpsPerSecond: number | null;
  retndReadBytesPerSecond: number | null;
  retndWriteBytesPerSecond: number | null;
}

export interface DriveYearsLeft {
  mean: number;
  sd: number | null;
  basis: string;
  weeks: number;
}

export interface DriveWarning {
  code: string;
  message: string;
}

export type RatingSource = "setting" | "table" | "wear";

export interface DriveWorkload {
  tbPerYear: number | null;
  ratedTbPerYear: number | null;
}

export interface DriveReading {
  id: string;
  path: string;
  model: string;
  kind: DriveKind;
  sizeBytes: number | null;
  sets: string[];
  readBytes: number | null;
  writtenBytes: number | null;
  readOps: number | null;
  writeOps: number | null;
  rates: DriveRates | null;
  retndReadBytes: number | null;
  retndWrittenBytes: number | null;
  retndCountedSince: string | null;
  wearPercent: number | null;
  powerOnDays: number | null;
  temperatureC: number | null;
  health: DriveHealth;
  ratingTbw: number | null;
  ratingSource: RatingSource | null;
  ratingSourceUrl: string | null;
  yearsLeft: DriveYearsLeft | null;
  yearsLeftReason: string | null;
  workload: DriveWorkload | null;
  warnings: DriveWarning[];
  missing: DriveMissing[];
  lastGoodReadAt?: string | null;
}

export interface DrivesReport {
  enabled: boolean;
  reader: string;
  readAt: string | null;
  drives: DriveReading[];
  missing: DriveMissing[];
}

export const COST_ROWS = [
  "storedPerGbMonth",
  "perThousandWrites",
  "perThousandReads",
  "perGbWritten",
  "perGbReadBack",
  "perGbSentOut",
  "monthlyForSet",
  "fullRestore"
] as const;

export type CostRowKey = (typeof COST_ROWS)[number];

export interface CostCell {
  value: number | null;
  atLeast: number | null;
  reason: string | null;
}

export interface CostLine {
  item: string;
  value: number | null;
  reason: string | null;
}

export interface CostRedundancy {
  copiesReason: string | null;
  scheme: string | null;
  placesAtLeast: boolean | null;
  placesKind: string | null;
  designedDurability: string | null;
  quote: string | null;
  sourceUrl: string | null;
}

export interface CostColumn {
  id: string;
  kind: "drive" | "provider";
  label: string;
  currency: string;
  copies: number | null;
  places: number | null;
  minimumStorageDays: number | null;
  earlyDeleteCharged: boolean | null;
  limitedBy: "writes" | "age" | null;
  pricesFrom: string | null;
  sourceUrl: string | null;
  converted: string | null;
  caveats: string[];
  lines: CostLine[];
  redundancy: CostRedundancy;
  cells: Record<CostRowKey, CostCell>;
}

export interface PriceFileInfo {
  collectedOn: string | null;
  source: "shipped" | "custom";
  problem: string | null;
}

export interface CostUsage {
  storedBytes: number;
  objects: number;
  writtenBytesPerMonth: number;
  putOpsPerMonth: number;
  readBytesPerMonth: number;
  restoreBytes: number;
  restoreObjects: number;
}

export interface StorageCostTable {
  set: string | null;
  currency: string;
  note: string;
  usage: CostUsage;
  priceFile: PriceFileInfo;
  columns: CostColumn[];
}

export interface DriveDeviceSetting {
  path: string;
  type: string;
  ratedTbw: number | null;
  boughtFor: number | null;
  replacementPrice: number | null;
  currency: string;
  bought: string | null;
  lifeLimitMonths: number | null;
  watts: number | null;
}

export interface DriveSettings {
  configured: boolean;
  readEvery: string;
  devices: DriveDeviceSetting[];
}

export interface DriveSettingsPatch {
  readEvery?: string;
  devices?: DriveDeviceSetting[];
}

export interface ProviderChoice {
  id: string;
  label: string;
}

export interface StorageCostSettings {
  configured: boolean;
  powerPricePerKwh: number | null;
  currency: string;
  hostSharePerMonth: number | null;
  compare: string[];
  priceFile: string;
  availableProviders: ProviderChoice[];
}

export interface StorageCostSettingsPatch {
  powerPricePerKwh?: number | null;
  currency?: string;
  hostSharePerMonth?: number | null;
  compare?: string[];
  priceFile?: string;
}