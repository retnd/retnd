import { LOCAL_DESTINATION_ID, RetndError } from "./contracts";
import type { RetentionSelection, RetentionSettings, RetentionTierSetting } from "./contracts";
import type { RetentionTierSlots, RetentionVerdict } from "@shared/types/backup";

export const ADDITIONAL_SCENARIO = "retention-additional";

export const RECOMMENDED_RETENTION_TIERS: RetentionTierSetting[] = [
  { name: "daily", granularity: "day", keep: 7 },
  { name: "weekly", granularity: "week", keep: 5 },
  { name: "monthly", granularity: "month", keep: 12 }
];

export const ADDITIONAL_DEPLOYMENT_RETENTION: RetentionSettings = {
  timezone: "Europe/Berlin",
  weekStartsOn: "monday",
  protectLastKnownGood: true,
  selection: "additional",
  tiers: RECOMMENDED_RETENTION_TIERS.map((t) => ({ ...t, medium: LOCAL_DESTINATION_ID }))
};

export function selectionRefusal(selection: RetentionSelection, tiers: RetentionTierSetting[] | undefined): RetndError | null {
  if (selection !== "additional") return null;
  if (tiers === undefined)
    return new RetndError({
      code: "INVALID_REQUEST",
      message: 'retention.selection "additional" needs a tiers list: the daily_days, weekly_months and monthly_months scalars have no spelling for it',
      correlationId: "cid_mockselection400"
    });
  const at = tiers.findIndex((t) => t.windowUnit);
  if (at < 0) return null;
  return new RetndError({
    code: "INVALID_REQUEST",
    message:
      "retention.tiers[" + at + "]: window_unit has no meaning under selection \"additional\", where keep is a number of backups rather than a look-back window; remove it",
    correlationId: "cid_mockselection400"
  });
}

const FILLED: Record<string, RetentionTierSlots["slots"]> = {
  day: [
    { slot: 1, bucket: "2026-08-28", backup: "backup-20260828.dump.zst", date: "2026-08-28" },
    { slot: 2, bucket: "2026-08-27", backup: "backup-20260827.dump.zst", date: "2026-08-27" },
    { slot: 3, bucket: "2026-08-26", backup: "backup-20260826.dump.zst", date: "2026-08-26" },
    { slot: 4, bucket: "2026-08-25", backup: "backup-20260825.dump.zst", date: "2026-08-25" }
  ],
  week: [
    { slot: 1, bucket: "2026-08-17", backup: "backup-20260823.dump.zst", date: "2026-08-23" },
    { slot: 2, bucket: "2026-08-10", backup: "backup-20260816.dump.zst", date: "2026-08-16" }
  ],
  month: [
    { slot: 1, bucket: "2026-07-01", backup: "backup-20260731.dump.zst", date: "2026-07-31" },
    { slot: 2, bucket: "2026-06-01", backup: "backup-20260630.dump.zst", date: "2026-06-30" }
  ]
};

export function additionalPlanSlots(tiers: RetentionTierSetting[]): RetentionTierSlots[] {
  return tiers.map((t) => {
    const filled = (FILLED[t.granularity] ?? []).slice(0, t.keep);
    return {
      tier: t.name.toUpperCase(),
      granularity: t.granularity,
      keep: t.keep,
      slots: [...filled, ...Array.from({ length: t.keep - filled.length }, (_, i) => ({ slot: filled.length + i + 1 }))]
    };
  });
}

const kept = (artifact: string, tier: string, extra: RetentionVerdict["tiers"] = []): RetentionVerdict => ({
  artifact,
  action: "KEEP",
  reason: "kept by the " + tier + " tier",
  tiers: [{ tier, selectedBy: "DISCOVERY" }, ...extra]
});

export const ADDITIONAL_PLAN_VERDICTS: RetentionVerdict[] = [
  kept("backup-20260828.dump.zst", "DAILY", [{ tier: "LAST_KNOWN_GOOD", selectedBy: "PROTECTION" }]),
  kept("backup-20260827.dump.zst", "DAILY"),
  kept("backup-20260826.dump.zst", "DAILY"),
  kept("backup-20260825.dump.zst", "DAILY"),
  kept("backup-20260823.dump.zst", "WEEKLY"),
  kept("backup-20260816.dump.zst", "WEEKLY"),
  kept("backup-20260731.dump.zst", "MONTHLY"),
  kept("backup-20260630.dump.zst", "MONTHLY"),
  { artifact: "backup-20260813.dump.zst", action: "REFUSE", reason: "sibling-prefix directory found at the computed path; refusing to delete", tiers: [] },
  {
    artifact: "backup-20260828-0100.dump.zst",
    action: "DELETE",
    reason: "Not selected by current retention policy",
    tiers: [],
    displacedBy: "backup-20260828.dump.zst"
  },
  {
    artifact: "backup-20260822.dump.zst",
    action: "DELETE",
    reason: "Not selected by current retention policy",
    tiers: [],
    displacedBy: "backup-20260823.dump.zst"
  }
];

export function additionalSnapshotSlots(tiers: RetentionTierSetting[], newestFirst: Array<{ snapshotId: string; runId: string }>): RetentionTierSlots[] {
  const filled: Record<string, RetentionTierSlots["slots"]> = {
    day: newestFirst.slice(0, 3).map((s, i) => ({
      slot: i + 1,
      bucket: "2026-09-" + String(13 - i).padStart(2, "0"),
      backup: s.snapshotId,
      runId: s.runId,
      date: "2026-09-" + String(13 - i).padStart(2, "0")
    })),
    week: newestFirst.slice(3, 4).map((s) => ({ slot: 1, bucket: "2026-08-31", backup: s.snapshotId, runId: s.runId, date: "2026-09-06" })),
    month: []
  };
  return tiers.map((t) => {
    const have = (filled[t.granularity] ?? []).slice(0, t.keep);
    return {
      tier: t.name.toUpperCase(),
      granularity: t.granularity,
      keep: t.keep,
      slots: [...have, ...Array.from({ length: t.keep - have.length }, (_, i) => ({ slot: have.length + i + 1 }))]
    };
  });
}
