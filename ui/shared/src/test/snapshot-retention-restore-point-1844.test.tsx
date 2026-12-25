import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";

import { ApiProvider } from "@shared/api/ApiContext";
import type { RetndApi } from "@shared/api/contracts";
import { createMockApi, resetMockFixtures } from "@shared/api/mock";
import { RETENTION_APPLY_POLL_MS } from "@shared/pages/followRetentionApply";
import { SnapshotRetentionPage } from "@shared/pages/SnapshotRetentionPage";
import { graph, resetGraphForTests } from "@shared/state/graph";
import { setsNode, versionNode } from "@shared/state/appNodes";
import type { Operation, VersionInfo } from "@shared/types/operation";
import type { SnapshotRetentionPreview } from "@shared/types/snapshot";
import { snapshotRetentionPath } from "@shared/utilities/routes";

const VERSION: VersionInfo = {
  api: "v1", service: "1.3.0", buildCommit: "9f4c1ab", goVersion: "go1.27.0",
  engine: "1.68.2", configRevision: "cfg_9f4c1ab", ready: true, compatible: true
};

const SENTENCE =
  "Before the first delete, m-new is read in full: every file in it is read back and checked, paced by the shared read limit. If it cannot be read or is damaged, nothing in this backup set is deleted.";

const DAMAGED =
  "The last read of m-new found damage on 2026-12-25 10:00: pack p9 is missing. It is read again before the first delete, and nothing in this backup set is deleted unless it reads clean.";

function operation(status: Operation["status"], error?: string): Operation {
  return {
    id: "op_snapret_reading", setId: "production/postgres-primary", setName: "production/postgres-primary", kind: "transfer",
    label: "snapshot retention apply", status, progress: null, cycle: null, nonDestructive: false, startedAt: "2026-12-25T10:00:00Z",
    ...(error ? { error } : {})
  };
}

async function rig(overrides: Partial<SnapshotRetentionPreview>, apply: Partial<SnapshotRetentionPreview>, getOperation?: RetndApi["getOperation"]) {
  const base = createMockApi();
  const plan = await base.getSnapshotRetention("production", "postgres-primary");
  const api: RetndApi = {
    ...base,
    getSnapshotRetention: () => Promise.resolve({ ...plan, ...overrides }),
    applySnapshotRetention: () => Promise.resolve({ ...plan, ...overrides, ...apply }),
    ...(getOperation ? { getOperation } : {})
  };
  const sets = await api.listSets();
  act(() => {
    graph.commit("test/seed", (tx) => {
      tx.set(versionNode, { data: VERSION, error: null, loading: false });
      tx.set(setsNode, { data: sets, error: null, loading: false });
    });
  });
  render(
    <MemoryRouter initialEntries={[snapshotRetentionPath("production", "postgres-primary")]}>
      <ApiProvider api={api}>
        <Routes>
          <Route path="/sets/:source/:set/snapshot-retention" element={<SnapshotRetentionPage readOnly={false} />} />
        </Routes>
      </ApiProvider>
    </MemoryRouter>
  );
  await screen.findByTestId("retention-plan");
}

async function confirmApply() {
  fireEvent.click(await screen.findByRole("button", { name: /^Apply plan/ }));
  fireEvent.click(await screen.findByRole("checkbox"));
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Apply plan" }));
  });
}

describe("snapshot retention reads the restore point before it deletes (#1844)", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    resetGraphForTests();
    resetMockFixtures();
    vi.restoreAllMocks();
  });

  it("says in the plan which restore point is read before the first delete", async () => {
    await rig({ restorePointRead: SENTENCE }, {});

    expect(screen.getByTestId("restore-point-read").textContent).toBe(SENTENCE);
  });

  it("stays on the apply and says what is being read until the operation completes", async () => {
    const getOperation = vi.fn().mockResolvedValueOnce(operation("running")).mockResolvedValue(operation("completed"));
    await rig({ restorePointRead: SENTENCE }, { running: true, operationId: "op_snapret_reading" }, getOperation);
    await confirmApply();

    expect(screen.getByTestId("apply-reading").textContent).toContain("m-new is read in full");
    expect(screen.getByTestId("apply-reading").textContent).toContain("Nothing is deleted until that read is done");
    expect(screen.queryByTestId("apply-result")).toBeNull();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    expect(screen.queryByTestId("apply-result")).toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    await waitFor(() => expect(screen.getByTestId("apply-result")).toBeTruthy());
    expect(getOperation).toHaveBeenCalledWith("op_snapret_reading");
  });

  it("shows the stale refusal when the set changed while the restore point was being read", async () => {
    const getOperation = vi.fn().mockResolvedValue(
      operation("failed", "RETENTION_PLAN_STALE: the backup set changed while the restore point was being read, so nothing was deleted")
    );
    await rig({ restorePointRead: SENTENCE }, { running: true, operationId: "op_snapret_reading" }, getOperation);
    await confirmApply();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
    expect(screen.getByTestId("apply-stale")).toBeTruthy();
  });

  it("says why nothing was deleted when the read found the restore point damaged", async () => {
    await rig({ restorePointRead: DAMAGED }, { deleteCount: 0, operationId: "op_snapret_1", restorePointRead: DAMAGED });
    await confirmApply();

    const held = await screen.findByTestId("apply-held");
    expect(held.textContent).toContain("Nothing was deleted");
    expect(held.textContent).toContain("pack p9 is missing");
  });
});
