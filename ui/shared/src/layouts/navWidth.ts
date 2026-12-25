export const NAV_WIDTH = { min: 160, max: 420, default: 206, step: 16 } as const;

const STORAGE_KEY = "retnd.nav.width";

export function clampNavWidth(width: number): number {
  if (!Number.isFinite(width)) return NAV_WIDTH.default;
  return Math.min(NAV_WIDTH.max, Math.max(NAV_WIDTH.min, Math.round(width)));
}

export function readNavWidth(): number {
  try {
    const stored = window.localStorage.getItem(STORAGE_KEY);
    return stored === null ? NAV_WIDTH.default : clampNavWidth(Number(stored));
  } catch {
    return NAV_WIDTH.default;
  }
}

export function saveNavWidth(width: number): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, String(clampNavWidth(width)));
  } catch {
    return;
  }
}
