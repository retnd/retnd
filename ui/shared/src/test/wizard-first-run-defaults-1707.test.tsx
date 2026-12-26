import { afterEach, describe, expect, it } from "vitest";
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
import { proveTheSource, railStep } from "./wizardWalk";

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
