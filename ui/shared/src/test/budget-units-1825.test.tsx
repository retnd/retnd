import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import type { RetndApi } from "@shared/api/contracts";
import { AssuranceSettingsCard } from "@shared/assurance/AssuranceSettingsCard";
import { AssuranceReadsCard } from "@shared/assurance/AssuranceReadsCard";
import { resetGraphForTests } from "@shared/state/graph";

afterEach(() => { cleanup(); resetGraphForTests(); });

const shell = (api: RetndApi, ui: React.ReactElement) => <MemoryRouter><ApiProvider api={api}>{ui}</ApiProvider></MemoryRouter>;

describe("#1825 a budget typed as 100GB is 100 GB everywhere", () => {
  it("is sent as 10^11 bytes, comes back in the field as 100GB and reads 100.0 GB on the Reads card", async () => {
    const api = createMockApi("default") as RetndApi;
    const patch = vi.spyOn(api, "patchAssuranceSettings");
    const first = render(shell(api, <AssuranceSettingsCard readOnly={false} />));
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Daily read budget" }), "100GB");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(patch).toHaveBeenCalledTimes(1));
    expect(patch).toHaveBeenCalledWith({ scrubReadBudgetPerDay: 100e9 });
    first.unmount();

    render(shell(api, <><AssuranceSettingsCard readOnly={false} /><AssuranceReadsCard /></>));
    expect(await screen.findByRole("textbox", { name: "Daily read budget" })).toHaveValue("100GB");
    expect(await screen.findByTestId("reads-budget")).toHaveTextContent("Daily budget 100.0 GB");
  });

  it("keeps GiB binary, so 3GiB is 3221225472 bytes and shows as 3GiB", async () => {
    const api = createMockApi("default") as RetndApi;
    const patch = vi.spyOn(api, "patchAssuranceSettings");
    render(shell(api, <AssuranceSettingsCard readOnly={false} />));
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Daily read budget" }), "3GiB");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(patch).toHaveBeenCalledWith({ scrubReadBudgetPerDay: 3 * 1024 ** 3 }));
  });
});
