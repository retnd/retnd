import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { RetentionPreviewDialog } from "@shared/pages/RetentionPreviewDialog";
import { SnapshotRetentionPage } from "@shared/pages/SnapshotRetentionPage";
import { ApiProvider } from "@shared/api/ApiContext";
import { httpApi } from "@shared/api/client";
import { createMockApi } from "@shared/api/mock";
import type { RetndApi } from "@shared/api/contracts";
import { resetGraphForTests } from "@shared/state/graph";
import type { RetentionPlan, RetentionTierSlots } from "@shared/types/backup";
import type { SnapshotRetentionPreview } from "@shared/types/snapshot";
import { snapshotRetentionPath } from "@shared/utilities/routes";

/**
 * Issue #1699, the slots view. Under selection: additional the preview
 * answers with each tier's slots (slot number, bucket, the backup holding
 * it, its date, and empty slots for the backups the set does not have yet)
 * and each DELETE names the backup that took its slot. Under overlapping
 * the answer carries neither and the screens read exactly as they did.
 */

const SLOTS: RetentionTierSlots[] = [
  {
    tier: "DAILY",
    granularity: "day",
    keep: 3,
    slots: [
      { slot: 1, bucket: "2026-12-17", backup: "backup-20261217.dump.zst", date: "2026-12-17" },
      { slot: 2, bucket: "2026-12-16", backup: "backup-20261216.dump.zst", date: "2026-12-16" },
      { slot: 3 }
    ]
  },
  {
    tier: "WEEKLY",
    granularity: "week",
    keep: 2,
    slots: [
      { slot: 1, bucket: "2026-11-30", backup: "backup-20261206.dump.zst", date: "2026-12-06" },
      { slot: 2 }
    ]
  },
  {
    tier: "MONTHLY",
    granularity: "month",
    keep: 2,
    slots: [
      { slot: 1, bucket: "2026-11-01", backup: "backup-20261130.dump.zst", date: "2026-11-30" },
      { slot: 2 }
    ]
  }
];

const PLAN: RetentionPlan = {
  planId: "retplan_slots_1",
  backupSetId: "production/postgres-primary",
  inventoryRevision: "inv_1",
  configRevision: "cfg_1",
  expiresAt: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
  keepCount: 5,
  deleteCount: 1,
  reclaimBytes: 2048,
  retention: {
    timezone: "UTC",
    weekStartsOn: "monday",
    protectLastKnownGood: true,
    selection: "additional",
    tiers: [
      { name: "daily", granularity: "day", keep: 3 },
      { name: "weekly", granularity: "week", keep: 2 },
      { name: "monthly", granularity: "month", keep: 2 }
    ]
  },
  retentionIsOverride: false,
  verdicts: [
    { artifact: "backup-20261217.dump.zst", action: "KEEP", reason: "kept", tiers: [{ tier: "DAILY", selectedBy: "DISCOVERY" }] },
    { artifact: "backup-20261216.dump.zst", action: "KEEP", reason: "kept", tiers: [{ tier: "DAILY", selectedBy: "DISCOVERY" }] },
    { artifact: "backup-20261206.dump.zst", action: "KEEP", reason: "kept", tiers: [{ tier: "WEEKLY", selectedBy: "DISCOVERY" }] },
    { artifact: "backup-20261130.dump.zst", action: "KEEP", reason: "kept", tiers: [{ tier: "MONTHLY", selectedBy: "DISCOVERY" }] },
    { artifact: "backup-20261217-early.dump.zst", action: "DELETE", reason: "Not selected by current retention policy", tiers: [], displacedBy: "backup-20261217.dump.zst" }
  ],
  moves: [],
  unconfirmedPlacements: [],
  slots: SLOTS
};

const OVERLAPPING_PLAN: RetentionPlan = {
  ...PLAN,
  retention: { ...PLAN.retention, selection: "overlapping" },
  verdicts: PLAN.verdicts.map((v) => ({ ...v, displacedBy: undefined })),
  slots: undefined
};

function renderDialog(plan: RetentionPlan) {
  const api: RetndApi = { ...createMockApi(), previewRetention: () => Promise.resolve(plan) };
  render(
    <ApiProvider api={api}>
      <RetentionPreviewDialog source="production" set="postgres-primary" open onClose={() => {}} />
    </ApiProvider>
  );
}

afterEach(() => {
  cleanup();
  resetGraphForTests();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("#1699 bucket labels", () => {
  function labelsFor(granularity: string, bucket: string): Promise<string> {
    const plan: RetentionPlan = {
      ...PLAN,
      slots: [{ tier: "ODD", granularity, keep: 1, slots: [{ slot: 1, bucket, backup: "odd.dump", date: bucket }] }]
    };
    renderDialog(plan);
    return screen.findByTestId("retention-slots").then((el) => within(el).getByTestId("retention-slot").textContent ?? "");
  }

  it("names a day, a week and a month the way the preview prints them", async () => {
    renderDialog(PLAN);
    const slots = await screen.findByTestId("retention-slots");
    const text = within(slots).getAllByTestId("retention-slot").map((r) => r.textContent ?? "");
    expect(text.some((t) => t.includes("2026-W49"))).toBe(true);
    expect(text.some((t) => t.includes("2026-11") && !t.includes("2026-11-"))).toBe(true);
  });

  it("names a quarter, a half year and a year", async () => {
    expect(await labelsFor("quarter", "2026-10-01")).toContain("2026-Q4");
    cleanup();
    expect(await labelsFor("half_year", "2026-07-01")).toContain("2026-H2");
    cleanup();
    expect(await labelsFor("year", "2026-01-01")).toMatch(/2026(?!-)/);
  });

  it("does not call a week an ISO week when the week does not start on a Monday", async () => {
    expect(await labelsFor("week", "2026-12-06")).toContain("week of 2026-12-06");
  });
});

describe("#1699 RetentionPreviewDialog under additional", () => {
  it("shows each tier's slots with number, bucket, backup, date and a verified mark", async () => {
    renderDialog(PLAN);
    const slots = await screen.findByTestId("retention-slots");

    const tiers = within(slots).getAllByTestId("retention-slots-tier");
    expect(tiers.map((t) => t.getAttribute("data-tier"))).toEqual(["DAILY", "WEEKLY", "MONTHLY"]);

    const daily = within(tiers[0]).getAllByTestId("retention-slot");
    expect(daily).toHaveLength(3);
    expect(daily[0]).toHaveTextContent("1");
    expect(daily[0]).toHaveTextContent("2026-12-17");
    expect(daily[0]).toHaveTextContent("backup-20261217.dump.zst");
    expect(within(daily[0]).getByTestId("slot-verified")).toHaveTextContent("Verified");

    const weekly = within(tiers[1]).getAllByTestId("retention-slot");
    expect(weekly[0]).toHaveTextContent("2026-W49");
    expect(weekly[0]).toHaveTextContent("2026-12-06");

    const monthly = within(tiers[2]).getAllByTestId("retention-slot");
    expect(monthly[0]).toHaveTextContent("2026-11");
  });

  it("shows an empty slot as empty, with no backup and no verified mark", async () => {
    renderDialog(PLAN);
    const slots = await screen.findByTestId("retention-slots");

    const empties = within(slots).getAllByTestId("retention-slot").filter((r) => r.getAttribute("data-filled") === "false");
    expect(empties).toHaveLength(3);
    for (const row of empties) {
      expect(within(row).getByTestId("slot-empty")).toHaveTextContent("Empty");
      expect(within(row).queryByTestId("slot-verified")).toBeNull();
    }
  });

  it("says which backup took the slot of one it would delete", async () => {
    renderDialog(PLAN);
    await screen.findByTestId("retention-slots");

    expect(screen.getByTestId("displaced-by")).toHaveTextContent("backup-20261217.dump.zst");
  });
});

describe("#1699 RetentionPreviewDialog under overlapping", () => {
  it("draws no slots and no displaced-by, so it reads as it did", async () => {
    renderDialog(OVERLAPPING_PLAN);
    await screen.findByText("Retention preview");
    await screen.findByText("backup-20261217.dump.zst");

    expect(screen.queryByTestId("retention-slots")).toBeNull();
    expect(screen.queryByTestId("displaced-by")).toBeNull();
    expect(screen.queryByText(/Empty/)).toBeNull();
  });
});

const RUN = "run-2026-12-17-0400";
const SNAPSHOT_SLOTS: RetentionTierSlots[] = [
  {
    tier: "DAILY",
    granularity: "day",
    keep: 2,
    slots: [
      { slot: 1, bucket: "2026-12-17", backup: "k7f3a91c22e8b40d", runId: RUN, date: "2026-12-17" },
      { slot: 2 }
    ]
  },
  {
    tier: "WEEKLY",
    granularity: "week",
    keep: 1,
    slots: [{ slot: 1, bucket: "2026-11-30", backup: "a1c4e77b90d2f6e5", runId: "run-2026-12-06-2200", date: "2026-12-06" }]
  }
];

function snapshotPreview(withSlots: boolean): SnapshotRetentionPreview {
  return {
    generatedAt: new Date().toISOString(),
    selection: withSlots ? "additional" : "overlapping",
    slots: withSlots ? SNAPSHOT_SLOTS : undefined,
    verdicts: [
      {
        runId: RUN,
        snapshotId: "k7f3a91c22e8b40d",
        action: "KEEP",
        startedAt: "2026-12-17T04:00:00Z",
        tiers: [{ tier: "DAILY", selectedBy: "DISCOVERY" }],
        holds: [],
        reason: "selected",
        holdReason: null
      },
      {
        runId: "run-2026-12-17-0100",
        snapshotId: "9d03aa51b2c7e118",
        action: "DELETE",
        startedAt: "2026-12-17T01:00:00Z",
        tiers: [],
        holds: [],
        reason: "no tier selects this snapshot, and every safety check passed",
        holdReason: null,
        displacedBy: withSlots ? "k7f3a91c22e8b40d" : undefined
      }
    ]
  };
}

function renderSnapshotPage(preview: SnapshotRetentionPreview) {
  const api: RetndApi = { ...createMockApi(), getSnapshotRetention: () => Promise.resolve(preview) };
  render(
    <MemoryRouter initialEntries={[snapshotRetentionPath("production", "postgres-primary")]}>
      <ApiProvider api={api}>
        <Routes>
          <Route path="/sets/:source/:set/snapshot-retention" element={<SnapshotRetentionPage readOnly={false} />} />
        </Routes>
      </ApiProvider>
    </MemoryRouter>
  );
}

describe("#1699 SnapshotRetentionPage", () => {
  it("shows the slots above the verdicts, empty slots included", async () => {
    renderSnapshotPage(snapshotPreview(true));
    const slots = await screen.findByTestId("retention-slots");

    const rows = within(slots).getAllByTestId("retention-slot");
    expect(rows).toHaveLength(3);
    expect(rows[0]).toHaveTextContent("k7f3a91c22e8b40d");
    expect(rows[0]).toHaveTextContent("2026-12-17");
    expect(within(rows[0]).getByTestId("slot-verified")).toBeTruthy();
    expect(rows[1].getAttribute("data-filled")).toBe("false");
    expect(rows[2]).toHaveTextContent("2026-W49");
  });

  it("names the snapshot that took the slot of a DELETE", async () => {
    renderSnapshotPage(snapshotPreview(true));
    await screen.findByTestId("retention-slots");

    expect(screen.getByTestId("displaced-by")).toHaveTextContent("k7f3a91c22e8b40d");
  });

  it("draws nothing extra under overlapping", async () => {
    renderSnapshotPage(snapshotPreview(false));
    await screen.findByText("9d03aa51b2c7e118");

    expect(screen.queryByTestId("retention-slots")).toBeNull();
    expect(screen.queryByTestId("displaced-by")).toBeNull();
  });
});

describe("#1699 the client reads slots and displaced_by off the wire", () => {
  function stub(body: unknown) {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({ ok: true, status: 200, headers: new Headers(), json: async () => body }))
    );
  }

  const wirePlan = (extra: Record<string, unknown>) => ({
    plan_id: "p1",
    backup_set_id: "production/postgres-primary",
    inventory_revision: "i",
    config_revision: "c",
    expires_at: "2030-01-01T00:00:00Z",
    keep_count: 1,
    delete_count: 1,
    reclaim_bytes: 0,
    retention_is_override: false,
    retention: { timezone: "UTC", week_starts_on: "monday", protect_last_known_good: true, selection: "additional", tiers: [] },
    verdicts: [{ artifact: "x", action: "DELETE", reason: "r", displaced_by: "y" }],
    ...extra
  });

  it("maps a plan's slots and a verdict's displaced_by", async () => {
    stub(
      wirePlan({
        slots: [{ tier: "DAILY", granularity: "day", keep: 2, slots: [{ slot: 1, backup: "y", bucket: "2026-12-17", date: "2026-12-17" }, { slot: 2 }] }]
      })
    );
    const plan = await httpApi.previewRetention("production", "postgres-primary");

    expect(plan.verdicts[0].displacedBy).toBe("y");
    expect(plan.slots).toEqual([
      { tier: "DAILY", granularity: "day", keep: 2, slots: [{ slot: 1, backup: "y", bucket: "2026-12-17", date: "2026-12-17", runId: undefined }, { slot: 2, backup: undefined, bucket: undefined, date: undefined, runId: undefined }] }
    ]);
  });

  it("maps a plan without slots to no slots", async () => {
    stub(wirePlan({ verdicts: [{ artifact: "x", action: "DELETE", reason: "r" }] }));
    const plan = await httpApi.previewRetention("production", "postgres-primary");

    expect(plan.slots ?? []).toEqual([]);
    expect(plan.verdicts[0].displacedBy).toBeUndefined();
  });

  it("maps the snapshot preview's selection, slots and displaced_by", async () => {
    stub({
      generated_at: "2026-12-17T10:00:00Z",
      selection: "additional",
      slots: [{ tier: "DAILY", granularity: "day", keep: 1, slots: [{ slot: 1, backup: "snap1", run_id: "run1", bucket: "2026-12-17", date: "2026-12-17" }] }],
      verdicts: [{ run_id: "r2", action: "DELETE", started_at: "2026-12-17T01:00:00Z", reason: "r", displaced_by: "snap1" }]
    });
    const preview = await httpApi.getSnapshotRetention("production", "postgres-primary");

    expect(preview.selection).toBe("additional");
    expect(preview.slots?.[0].slots[0]).toMatchObject({ slot: 1, backup: "snap1", runId: "run1" });
    expect(preview.verdicts[0].displacedBy).toBe("snap1");
  });

  it("maps the schema's recommended chain and selections", async () => {
    stub({
      retention: { timezone: "UTC", week_starts_on: "monday", protect_last_known_good: true, selection: "additional", tiers: [] },
      capacity: { cap_bytes: 0, warning_free_bytes: 0, critical_free_bytes: 0, safety_margin_bytes: 0 },
      service: { poll_interval_seconds: 60 },
      mediums: [],
      schema: {
        storage: { verification_classes: [], medium_disclosure: "", retrieval_disclosure: "" },
        service: { min_poll_interval_seconds: 30 },
        retention: {
          granularities: [],
          window_units: [],
          tier_name_pattern: "^[a-z]+$",
          reserved_tier_name: "last_known_good",
          keep_max: 10000,
          period_days_max: 3650,
          default_tiers: [],
          selections: ["overlapping", "additional"],
          recommended_selection: "additional",
          recommended_tiers: [{ name: "daily", granularity: "day", keep: 7 }]
        }
      }
    });
    const settings = await httpApi.getSettings();

    expect(settings.schema.retention.selections).toEqual(["overlapping", "additional"]);
    expect(settings.schema.retention.recommendedSelection).toBe("additional");
    expect(settings.schema.retention.recommendedTiers?.[0]).toMatchObject({ name: "daily", keep: 7 });
  });
});

