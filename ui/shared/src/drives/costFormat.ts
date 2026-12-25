import type { CostCell } from "./types";
import { MISSING } from "./driveText";

export function formatMoney(value: number | null, currency: string): string {
  if (value === null) return MISSING;
  if (value === 0 || Math.abs(value) >= 0.01) return value.toFixed(2) + " " + currency;
  const decimals = Math.min(20, 1 - Math.floor(Math.log10(Math.abs(value))));
  return value.toFixed(decimals) + " " + currency;
}

export const cellText = (cell: CostCell, currency: string): string => formatMoney(cell.value, currency);

export function minimumStorageText(days: number | null): string {
  if (days === null) return MISSING;
  if (days === 0) return "none";
  return days === 1 ? "1 day" : days + " days";
}
