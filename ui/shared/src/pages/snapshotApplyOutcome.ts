export interface SnapshotApplyOutcome {
  deleted: number;
  held: number;
  restorePointRead?: string;
  heldReason?: string;
}

export function snapshotApplyOutcome(result: string | undefined): SnapshotApplyOutcome | null {
  if (!result) return null;
  let parsed: { delete_count?: unknown; held_count?: unknown; restore_point_read?: unknown; held_reason?: unknown };
  try {
    parsed = JSON.parse(result);
  } catch {
    return null;
  }
  if (typeof parsed.delete_count !== "number") return null;
  return {
    deleted: parsed.delete_count,
    held: typeof parsed.held_count === "number" ? parsed.held_count : 0,
    ...(typeof parsed.restore_point_read === "string" && parsed.restore_point_read ? { restorePointRead: parsed.restore_point_read } : {}),
    ...(typeof parsed.held_reason === "string" && parsed.held_reason ? { heldReason: parsed.held_reason } : {})
  };
}
