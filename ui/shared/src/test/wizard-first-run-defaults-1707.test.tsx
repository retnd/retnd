import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { BackupSetWizardPage } from "@shared/pages/BackupSetWizardPage";
import { PlatformProvider } from "@shared/platform/PlatformContext";
import { genericBridge } from "../../../../apps/generic/frontend/platform";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { RetndError } from "@shared/api/contracts";
import type { ApiError, RetndApi } from "@shared/api/contracts";
import { resetGraphForTests } from "@shared/state/graph";
import { acknowledgeRemoteDeletion, proveTheSource, railStep } from "./wizardWalk";

function renderWizard(api: RetndApi) {
  return render(
    <MemoryRouter>
      <ApiProvider api={api}>
        <PlatformProvider bridge={genericBridge}>
          <BackupSetWizardPage readOnly={false} />
        </PlatformProvider>
      </ApiProvider>
    </MemoryRouter>
  );
}

afterEach(() => {
  vi.useRealTimers();
  cleanup();
  resetGraphForTests();
});

describe("#1707 the Engine step on an instance with no configuration", () => {
  it("is answered by the same call a configured instance gets", async () => {
    await expect(createMockApi("first-run").getNewBackupSetDefaults()).resolves.toHaveLength(2);
  });

  it("opens on the engine's answer and its sentence", async () => {
    renderWizard(createMockApi("first-run"));
    await proveTheSource();
    await userEvent.click(railStep("Engine"));
    expect(await screen.findByTestId("engine-reason")).toHaveTextContent(/cannot be walked in bounded memory/);
    expect(screen.getByTestId("engine-suggested")).toBeInTheDocument();
  });

  it.each([
    ["the instance is not configured", "NOT_CONFIGURED", "this instance has not been configured yet; complete the setup flow at /api/v1/system/first-run first"],
    ["the engine failed", "INTERNAL", "failed to read the defaults a new backup set starts from"]
  ])("stays usable with plain defaults and one quiet line when %s", async (_why, code, message) => {
    const api = createMockApi("first-run");
    api.getNewBackupSetDefaults = () => Promise.reject(new RetndError({ code: code as ApiError["code"], message, correlationId: "cid_1707" }));
    renderWizard(api);
    await proveTheSource();
    await userEvent.click(railStep("Engine"));

    expect(await screen.findByTestId("engine-defaults-unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByText(/has not been configured yet/i)).toBeNull();
    expect(screen.queryByRole("button", { name: /retry/i })).toBeNull();
    expect(screen.getByRole("radio", { name: /Artifact/ })).toBeEnabled();
    expect(screen.getByRole("radio", { name: /Incremental/ })).toBeEnabled();
    await waitFor(() => expect(screen.getByRole("button", { name: "Continue" })).toBeEnabled());
  });
});

const QUIET_LOCAL = "No suggestion is available right now. Pick an engine to go on.";
const DEFAULTS_ROUTE = /GET \/backup-sets\/defaults/;

function renderFirstRun(api: RetndApi, onDone: () => void = () => {}) {
  return render(
    <MemoryRouter>
      <ApiProvider api={api}>
        <PlatformProvider bridge={genericBridge}>
          <BackupSetWizardPage readOnly={false} firstRun onFirstRunComplete={onDone} />
        </PlatformProvider>
      </ApiProvider>
    </MemoryRouter>
  );
}

async function chooseDirectory() {
  await userEvent.click(screen.getByRole("radio", { name: /A directory on this machine/ }));
  const name = screen.getByLabelText("Backup set name");
  await userEvent.clear(name);
  await userEvent.type(name, "photos");
  const folder = screen.getByLabelText("Directory to back up");
  await userEvent.clear(folder);
  await userEvent.type(folder, "/srv/photos");
}

const continueButton = () => screen.getByRole("button", { name: "Continue" });

const failing = (api: RetndApi) => {
  api.getNewBackupSetDefaults = () => Promise.reject(new RetndError({ code: "INTERNAL" as ApiError["code"], message: "failed", correlationId: "cid_1707" }));
  return api;
};

describe("#1707 a directory source has no engine to fall back on", () => {
  it("keeps Continue off until an engine is picked, then saves through to the end", async () => {
    const api = failing(createMockApi("first-run"));
    const completeFirstRun = vi.spyOn(api, "completeFirstRun");
    let finished = false;
    renderFirstRun(api, () => { finished = true; });
    await chooseDirectory();
    await userEvent.click(railStep("Engine"));

    expect(await screen.findByTestId("engine-defaults-unavailable")).toHaveTextContent(QUIET_LOCAL);
    expect(continueButton()).toBeDisabled();
    expect(railStep("Repository")).toBeDisabled();

    await userEvent.click(screen.getByRole("radio", { name: /Artifact/ }));
    expect(continueButton()).toBeEnabled();

    await acknowledgeRemoteDeletion();
    await userEvent.click(railStep("Review"));
    expect(screen.getByTestId("review-engine")).not.toHaveTextContent(DEFAULTS_ROUTE);
    const save = screen.getAllByRole("button", { name: /save|finish/i }).filter((b) => !(b as HTMLButtonElement).disabled);
    await userEvent.click(save[0]);

    await waitFor(() => expect(completeFirstRun).toHaveBeenCalledTimes(1));
    expect(completeFirstRun.mock.calls[0][0].engine).toBe("artifact");
    await waitFor(() => expect(finished).toBe(true));
  });

  it("leaves an SSH source's Continue on", async () => {
    renderFirstRun(failing(createMockApi("first-run")));
    await proveTheSource();
    await userEvent.click(railStep("Engine"));
    expect(await screen.findByTestId("engine-defaults-unavailable")).toBeInTheDocument();
    expect(continueButton()).toBeEnabled();
  });
});

describe("#1707 an answer that names nothing usable reads as unavailable", () => {
  type Defaults = Awaited<ReturnType<RetndApi["getNewBackupSetDefaults"]>>;
  const cases: [string, (real: Defaults) => Defaults][] = [
    ["an empty list", () => []],
    ["a list without this source", (real) => real.filter((d) => d.remoteType !== "local")],
    ["an unknown engine name", (real) => real.map((d) => ({ ...d, engine: "foo" as never }))]
  ];
  it.each(cases)("%s", async (_name, make) => {
    const api = createMockApi("first-run");
    const real = await api.getNewBackupSetDefaults();
    api.getNewBackupSetDefaults = () => Promise.resolve(make(real));
    renderFirstRun(api);
    await chooseDirectory();
    await userEvent.click(railStep("Engine"));
    expect(await screen.findByTestId("engine-defaults-unavailable")).toHaveTextContent(QUIET_LOCAL);
    expect(screen.queryByText(/Reading what the engine suggests/)).toBeNull();
    await userEvent.click(screen.getByRole("radio", { name: /Artifact/ }));
    await acknowledgeRemoteDeletion();
    await userEvent.click(railStep("Review"));
    expect(screen.getByTestId("review-engine")).not.toHaveTextContent(DEFAULTS_ROUTE);
  });

  it("a call that never answers", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const api = createMockApi("first-run");
    api.getNewBackupSetDefaults = () => new Promise(() => {});
    renderFirstRun(api);
    await chooseDirectory();
    await userEvent.click(railStep("Engine"));
    expect(screen.getByText(/Reading what the engine suggests/)).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(20000);
    expect(await screen.findByTestId("engine-defaults-unavailable")).toHaveTextContent(QUIET_LOCAL);
    expect(screen.queryByText(/Reading what the engine suggests/)).toBeNull();
  });
});
