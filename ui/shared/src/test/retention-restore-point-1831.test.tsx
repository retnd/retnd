import { afterEach, describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { RetentionPreviewDialog } from "@shared/pages/RetentionPreviewDialog";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { resetGraphForTests } from "@shared/state/graph";
import type { RetentionPlan } from "@shared/types/backup";

const PLAN: RetentionPlan = {
  planId: "retplan_rp_1",
  backupSetId: "production/postgres-primary",
  inventoryRevision: "inv_1",
  configRevision: "cfg_1",
  expiresAt: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
  keepCount: 1,
  deleteCount: 1,
  retention: { timezone: "UTC", weekStartsOn: "monday", protectLastKnownGood: true, tiers: [{ name: "daily", granularity: "day", keep: 4 }] },
  retentionIsOverride: false,
  reclaimBytes: 2048,
  verdicts: [
    { artifact: "new.dump", action: "KEEP", reason: "kept", tiers: [{ tier: "LAST_KNOWN_GOOD", selectedBy: "PROTECTION" }] },
    { artifact: "old.dump", action: "DELETE", reason: "not selected", tiers: [] }
  ],
  moves: [],
  unconfirmedPlacements: []
};

const SENTENCE =
  "Before the first delete, new.dump is read in full and compared with the journal. If it no longer matches, it is quarantined and this plan is made again without it, and if it cannot be read, nothing in this backup set is deleted.";

function renderWith(plan: RetentionPlan) {
  const api = { ...createMockApi(), previewRetention: () => Promise.resolve(plan) };
  render(
    <ApiProvider api={api}>
      <RetentionPreviewDialog source="production" set="postgres-primary" open onClose={() => {}} />
    </ApiProvider>
  );
}

describe("RetentionPreviewDialog restore point read (#1831)", () => {
  afterEach(() => {
    resetGraphForTests();
  });

  it("says in a plain sentence which copy is read in full before the first delete", async () => {
    renderWith({ ...PLAN, restorePointRead: SENTENCE });
    await screen.findByText(/Plan retplan_rp_1/);
    expect(screen.getByText(SENTENCE)).toBeTruthy();
  });

  it("shows no such sentence when the plan carries none", async () => {
    renderWith(PLAN);
    await screen.findByText(/Plan retplan_rp_1/);
    expect(screen.queryByText(/is read in full/)).toBeNull();
  });
});
