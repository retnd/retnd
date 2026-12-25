import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";

import { ApiProvider } from "@shared/api/ApiContext";
import type { RetndApi } from "@shared/api/contracts";
import { RetndError } from "@shared/api/contracts";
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

function operation(status: Operation["status"], error?: string, result?: object): Operation {
  return {
    id: "op_snapret_reading", setId: "production/postgres-primary", setName: "production/postgres-primary", kind: "transfer",
    label: "snapshot retention apply", status, progress: null, cycle: null, nonDestructive: false, startedAt: "2026-12-25T10:00:00Z",
    ...(error ? { error } : {}),
    ...(result ? { result: JSON.stringify(result) } : {})
  };
}

async function rig(overrides: Partial<SnapshotRetentionPreview>, apply: Partial<SnapshotRetentionPreview>, getOperation?: RetndApi["getOperation"], applyFn?: RetndApi["applySnapshotRetention"]) {
  const base = createMockApi();
  const plan = await base.getSnapshotRetention("production", "postgres-primary");
  const api: RetndApi = {
    ...base,
    getSnapshotRetention: () => Promise.resolve({ ...plan, ...overrides }),
    applySnapshotRetention: applyFn ?? (() => Promise.resolve({ ...plan, ...overrides, ...apply })),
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
    expect(screen.queryByTestId("apply-result")).toBeNull();
    expect(screen.queryByTestId("apply-held")).toBeNull();
  });

  const READ_CLEAN = "m-new, the restore point that stays, was read in full on 2026-12-25 10:00 UTC and read clean.";
  const finished = (result: object) => vi.fn().mockResolvedValue(operation("completed", undefined, result));
  const afterOnePoll = async () => {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(RETENTION_APPLY_POLL_MS);
    });
  };

  it("shows a failure after the 202 that is not a stale plan", async () => {
    const getOperation = vi.fn().mockResolvedValue(
      operation("failed", "interrupted by restart, some snapshots may already have been deleted; open the retention plan again to see what is left")
    );
    await rig({ restorePointRead: SENTENCE }, { running: true, operationId: "op_snapret_reading" }, getOperation);
    await confirmApply();
    await afterOnePoll();

    const failed = await screen.findByTestId("apply-failed");
    expect(failed.textContent).toContain("interrupted by restart");
    expect(screen.queryByTestId("apply-reading")).toBeNull();
    expect(screen.queryByTestId("apply-result")).toBeNull();
  });

  it("gives the real reason when the read was clean and the deletes were held for another reason", async () => {
    const getOperation = finished({
      keep_count: 2, delete_count: 0, deleted_runs: [], refused_runs: ["a", "b"], held_count: 2,
      restore_point_read: READ_CLEAN, held_reason: "bad news was reported for the restore point m-new after it was read"
    });
    await rig({ restorePointRead: SENTENCE, deleteCount: 2 }, { running: true, operationId: "op_snapret_reading" }, getOperation);
    await confirmApply();
    await afterOnePoll();

    const held = await screen.findByTestId("apply-held");
    expect(held.textContent).toContain("Nothing was deleted");
    expect(held.textContent).toContain("bad news was reported for the restore point m-new after it was read");
    expect(held.textContent).not.toContain("read clean");
  });

  it("says all three were deleted when the operation result says so", async () => {
    const getOperation = finished({ keep_count: 2, delete_count: 3, deleted_runs: ["a", "b", "c"], refused_runs: [], held_count: 0, restore_point_read: READ_CLEAN });
    await rig({ restorePointRead: SENTENCE, deleteCount: 3 }, { running: true, operationId: "op_snapret_reading" }, getOperation);
    await confirmApply();
    await afterOnePoll();

    const done = await screen.findByTestId("apply-result");
    expect(done.textContent).toContain("3 snapshots deleted");
    expect(done.textContent).not.toContain("held");
    expect(screen.queryByTestId("apply-held")).toBeNull();
  });

  it("reads as held, not as applied, when the read held every delete after the 202", async () => {
    const getOperation = finished({ keep_count: 2, delete_count: 0, deleted_runs: [], refused_runs: ["a", "b", "c"], held_count: 3, restore_point_read: DAMAGED });
    await rig({ restorePointRead: SENTENCE, deleteCount: 3 }, { running: true, operationId: "op_snapret_reading" }, getOperation);
    await confirmApply();
    await afterOnePoll();

    const held = await screen.findByTestId("apply-held");
    expect(held.textContent).toContain("Nothing was deleted");
    expect(held.textContent).toContain("pack p9 is missing");
    expect(screen.queryByTestId("apply-result")).toBeNull();
  });

  it("says how many went and how many were held when only some were held", async () => {
    const getOperation = finished({ keep_count: 2, delete_count: 1, deleted_runs: ["a"], refused_runs: ["b", "c"], held_count: 2, restore_point_read: READ_CLEAN });
    await rig({ restorePointRead: SENTENCE, deleteCount: 3 }, { running: true, operationId: "op_snapret_reading" }, getOperation);
    await confirmApply();
    await afterOnePoll();

    const done = await screen.findByTestId("apply-result");
    expect(done.textContent).toContain("1 snapshot deleted");
    expect(done.textContent).toContain("2 held");
    expect(done.textContent).not.toContain("3 snapshots deleted");
    expect(done.textContent).toContain(READ_CLEAN);
  });

  it("says why nothing was deleted when the read found the restore point damaged", async () => {
    await rig({ restorePointRead: DAMAGED }, { deleteCount: 0, operationId: "op_snapret_1", restorePointRead: DAMAGED });
    await confirmApply();

    const held = await screen.findByTestId("apply-held");
    expect(held.textContent).toContain("Nothing was deleted");
    expect(held.textContent).toContain("pack p9 is missing");
  });

  const STILL = "An earlier read of this backup set's restore point was given up on and is still running, so no new read is started until the storage answers it or the daemon restarts.";

  async function refusedWithStillRunning() {
    const apply = vi.fn().mockRejectedValue(
      new RetndError({ code: "RETENTION_READ_STILL_RUNNING", message: STILL, correlationId: "cid_still" })
    );
    await rig({ restorePointRead: SENTENCE }, {}, undefined, apply);
    await confirmApply();
    return apply;
  }

  it("shows the server's message for a read that is still running and offers Preview again (#1859)", async () => {
    await refusedWithStillRunning();

    const notice = await screen.findByTestId("apply-busy");
    expect(notice.textContent).toBe(STILL + " Nothing was deleted.");
    const dialog = within(screen.getByRole("dialog"));
    expect(dialog.getByRole("button", { name: "Preview again" })).toBeTruthy();
    expect(dialog.queryByRole("button", { name: "Apply plan" })).toBeNull();
  });

  it("does not send the spent plan a second time after that refusal (#1859)", async () => {
    const apply = await refusedWithStillRunning();
    await screen.findByTestId("apply-busy");

    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Preview again" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(apply).toHaveBeenCalledTimes(1);
    expect((screen.getByRole("button", { name: /^Apply plan/ }) as HTMLButtonElement).disabled).toBe(true);
  });
});
