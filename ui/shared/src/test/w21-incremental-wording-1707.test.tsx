import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { act, cleanup, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { DashboardPage } from "@shared/pages/DashboardPage";
import { OperationProgress } from "@shared/components/OperationProgress";
import { graph, resetGraphForTests } from "@shared/state/graph";
import { operationsNode } from "@shared/state/appNodes";
import tooltips from "@shared/tooltips/tooltips.json";
import type { Operation, SystemHealth } from "@shared/types/operation";

const HEALTH: SystemHealth = {
  generatedAt: "2026-08-29T06:00:00Z",
  serviceRunning: true,
  backupHealth: "healthy",
  backupHealthReason: "every set is fresh",
  newestVerifiedBackupAt: "2026-08-29T02:00:00Z",
  lastCompletedBackupAt: "2026-08-29T02:00:00Z",
  oldestSetFreshnessHours: 4,
  setsHealthy: 1, setsDegraded: 0, setsStale: 0, setsFailing: 0,
  quarantinedCount: 0, readOnlyRetainedCount: 0, retainedCount: null,
  storageState: "nominal", storageReadingsUnavailable: 0
};

function operation(over: Record<string, unknown> = {}): Operation {
  return {
    id: "op_1", setId: "", setName: "All backup sets",
    kind: "transfer", label: "run cycle", status: "running",
    progress: {
      observedAt: "2026-08-29T01:00:05Z", sequence: 1, stage: "transferring",
      backupSetId: "production/uploads", backupSetsDone: 0, backupSetsTotal: 1,
      artifact: "the whole snapshot", artifactsDone: 0
    },
    nonDestructive: false, startedAt: "2026-08-29T01:00:00Z", cycle: null,
    ...over
  } as Operation;
}

async function renderDashboard(operations: Operation[]) {
  const api = createMockApi();
  const sets = await api.listSets();
  act(() => {
    graph.commit("test/seed", (tx) => {
      tx.set(operationsNode, { data: operations, error: null, loading: false });
    });
  });
  render(
    <MemoryRouter>
      <ApiProvider api={api}>
        <DashboardPage
          readOnly={false}
          health={{ data: HEALTH, error: null, loading: false, reload: () => {} }}
          sets={{ data: sets, error: null, loading: false, reload: () => {} }}
        />
      </ApiProvider>
    </MemoryRouter>
  );
  await act(async () => {});
}

describe("what an operation says about deleting (1707, W2.1 F1)", () => {
  beforeEach(() => resetGraphForTests());
  afterEach(() => cleanup());

  it("a snapshot restore never talks about a remote artifact being removed", () => {
    render(<OperationProgress operation={operation({ action: "restore_snapshot", label: "restore snapshot" })} />);
    expect(screen.queryByText(/remote artifact/i)).toBeNull();
    expect(screen.getByText(/nothing is deleted from the source/i)).toBeTruthy();
  });

  it("a snapshot verification never talks about a remote artifact being removed", () => {
    render(<OperationProgress operation={operation({ action: "verify_snapshot", label: "verify snapshot" })} />);
    expect(screen.queryByText(/remote artifact/i)).toBeNull();
    expect(screen.getByText(/nothing is deleted/i)).toBeTruthy();
  });

  it("a run cycle says the artifact engine deletes only after a commit and the incremental one never deletes from the source", () => {
    render(<OperationProgress operation={operation({ action: "run_cycle" })} />);
    const sentence = screen.getByText(/removed only after the NAS copy is verified and durably committed/i);
    expect(sentence.textContent).toMatch(/incremental/i);
    expect(sentence.textContent).toMatch(/never deletes/i);
  });

  it("a snapshot restore does not draw a Cleaning remote source stage, because nothing is ever cleaned", () => {
    render(<OperationProgress operation={operation({ action: "restore_snapshot", label: "restore snapshot" })} />);
    expect(screen.getByText("Transferring")).toBeTruthy();
    expect(screen.queryByText(/Cleaning remote source/i)).toBeNull();
  });

  it("control: a run cycle still draws the Cleaning remote source stage", () => {
    render(<OperationProgress operation={operation({ action: "run_cycle" })} />);
    expect(screen.getByText(/Cleaning remote source/i)).toBeTruthy();
  });

  it("a cycle that walked no artifacts does not claim every backup it touched reached durable storage", async () => {
    await renderDashboard([
      operation({
        status: "completed", progress: null,
        cycle: { backupSetsProcessed: 1, artifactsWalked: 0, artifactsThrough: 0, moves: null }
      })
    ]);
    const panel = screen.getByRole("region", { name: "Last run cycle" });
    expect(within(panel).queryByText(/Every backup this cycle had a reason to touch/i)).toBeNull();
    expect(within(panel).getByText(/no artifacts to copy/i).textContent).toMatch(/restore points/i);
  });
});

describe("what Save and enable says about a run (1707, W2.1 F2)", () => {
  it("does not promise that no backup starts, because the schedule runs a never-run set within seconds", () => {
    const html = (tooltips as Record<string, { html: string }>)["wizard.set.save-enable"].html;
    expect(html).not.toMatch(/No backup starts now/i);
    expect(html).toMatch(/first run/i);
    expect(html).toMatch(/within (a few )?seconds/i);
  });

  it("keeps Save, enable and run as the one that asks for the run itself", () => {
    const html = (tooltips as Record<string, { html: string }>)["wizard.set.save-enable-run"].html;
    expect(html).toMatch(/immediately/i);
  });
});
