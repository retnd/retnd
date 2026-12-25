import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { RetentionPreviewDialog } from "@shared/pages/RetentionPreviewDialog";
import { RETENTION_APPLY_POLL_MS } from "@shared/pages/followRetentionApply";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { resetGraphForTests } from "@shared/state/graph";
import type { Operation } from "@shared/types/operation";
import type { RetentionPlan } from "@shared/types/backup";

const SENTENCE =
  "Before the first delete, new.dump is read in full and compared with the journal. If it no longer matches, it is quarantined and this plan is made again without it, and if it cannot be read, nothing in this backup set is deleted.";

const PLAN: RetentionPlan = {
  planId: "retplan_rp_2",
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
  unconfirmedPlacements: [],
  restorePointRead: SENTENCE
};

function operation(status: Operation["status"], error?: string): Operation {
  return {
    id: "op_reading_1", setId: "production/postgres-primary", setName: "production/postgres-primary", kind: "transfer",
    label: "retention apply", status, progress: null, cycle: null, nonDestructive: false, startedAt: "2026-12-25T10:00:00Z",
    ...(error ? { error } : {})
  };
}

async function applyWith(getOperation: ReturnType<typeof vi.fn>, onClose: () => void) {
  const api = {
    ...createMockApi(),
    previewRetention: () => Promise.resolve(PLAN),
    applyRetention: () => Promise.resolve({ ...PLAN, operationId: "op_reading_1", running: true }),
    getOperation
  };
  render(
    <ApiProvider api={api}>
      <RetentionPreviewDialog source="production" set="postgres-primary" open onClose={onClose} />
    </ApiProvider>
  );
  await screen.findByText(/Plan retplan_rp_2/);
  fireEvent.click(screen.getByRole("button", { name: "Continue…" }));
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: /^Delete \d+ backups$/ }));
  });
}

describe("RetentionPreviewDialog while the restore point is being read (#1831)", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });
  afterEach(() => {
    vi.useRealTimers();
    resetGraphForTests();
  });

  it("stays open and says what is being read until the operation completes", async () => {
    const getOperation = vi.fn().mockResolvedValueOnce(operation("running")).mockResolvedValue(operation("completed"));
    const onClose = vi.fn();
    await applyWith(getOperation, onClose);

    const status = screen.getByRole("status");
    expect(status.textContent).toContain("new.dump is read in full");
    expect(status.textContent).toContain("Nothing is deleted until that read is done");
    expect(onClose).not.toHaveBeenCalled();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    expect(getOperation).toHaveBeenCalledWith("op_reading_1");
    expect(onClose).not.toHaveBeenCalled();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("shows the stale refusal when the backup set changed while it was being read", async () => {
    const getOperation = vi.fn().mockResolvedValue(
      operation("failed", "RETENTION_PLAN_STALE: the backup set changed while the restore point was being read, so nothing was deleted")
    );
    const onClose = vi.fn();
    await applyWith(getOperation, onClose);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByText("Plan rejected")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Review new plan" })).toBeTruthy();
  });
  it("does not claim that no files were deleted when the apply failed after it began deleting", async () => {
    const getOperation = vi.fn().mockResolvedValue(
      operation("failed", "the apply was interrupted by a restart while deleting, so some files may already have been deleted: old.dump")
    );
    await applyWith(getOperation, vi.fn());

    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    expect(document.body.textContent).toContain("some files may already have been deleted: old.dump");
    expect(document.body.textContent).not.toContain("No files were deleted");
  });

  it("says no files were deleted when the apply failed before it deleted anything", async () => {
    const getOperation = vi.fn().mockResolvedValue(
      operation("failed", "the apply was interrupted by a restart before it deleted anything, so no files were deleted")
    );
    await applyWith(getOperation, vi.fn());

    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    expect(document.body.textContent).toContain("No files were deleted");
  });
});
