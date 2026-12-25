import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import type { Scenario } from "@shared/api/mock";
import type { RetndApi } from "@shared/api/contracts";
import { AssuranceSettingsCard } from "@shared/assurance/AssuranceSettingsCard";
import { AssuranceSection } from "@shared/assurance/AssuranceSection";
import { AssuranceReadsCard } from "@shared/assurance/AssuranceReadsCard";
import { resetGraphForTests } from "@shared/state/graph";

const SET = "production/postgres-primary";

const mount = (ui: React.ReactElement, scenario: Scenario = "default") => {
  const api = createMockApi(scenario) as RetndApi;
  render(<MemoryRouter><ApiProvider api={api}>{ui}</ApiProvider></MemoryRouter>);
  return api;
};

afterEach(() => { cleanup(); resetGraphForTests(); });

describe("#1825 the settings card chooses priority, read rate and budget", () => {
  it("shows the three controls with what is in force", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />);
    expect(await screen.findByRole("combobox", { name: "Priority" })).toHaveValue("drive_life");
    expect(screen.getByRole("textbox", { name: "Read rate limit" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Daily read budget" })).toBeInTheDocument();
  });

  it("spells out the cost of both modes before anything is saved", async () => {
    const api = mount(<AssuranceSettingsCard readOnly={false} />);
    const patch = vi.spyOn(api, "patchAssuranceSettings");
    const cost = await screen.findByTestId("read-cost");
    const life = within(cost).getByTestId("cost-drive_life");
    const integrity = within(cost).getByTestId("cost-integrity");
    expect(life).toHaveTextContent(/GB a day/);
    expect(integrity).toHaveTextContent(/TB a day/);
    expect(life).toHaveTextContent(/\d+\.\d days/);
    expect(integrity).toHaveTextContent(/1h 39m|99 minutes|1h 39m 0s/);
    expect(life).toHaveAttribute("data-selected", "true");
    expect(patch).not.toHaveBeenCalled();
  });

  it("says what the settings cap each mode's reads at", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />);
    const cost = await screen.findByTestId("read-cost");
    expect(within(cost).getByTestId("cost-drive_life")).toHaveTextContent(/cap it at .* a day/);
    expect(within(cost).getByTestId("cost-integrity").textContent).not.toMatch(/cap it at/);
  });

  it("gives a hard disk's share of its yearly workload and no years left", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />);
    const cost = await screen.findByTestId("read-cost");
    expect(within(cost).getByTestId("cost-share-integrity")).toHaveTextContent(/times the 180 TB a year/);
    expect(within(cost).getByTestId("cost-share-drive_life")).toHaveTextContent(/%.*180 TB a year/);
    expect(cost.textContent).not.toMatch(/years? (left|remaining)/i);
  });

  it("says nothing about a share when the drive is not known, and says why", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />, "io-no-drive");
    const cost = await screen.findByTestId("read-cost");
    expect(within(cost).queryByTestId("cost-share-integrity")).toBeNull();
    expect(cost).toHaveTextContent(/rating is not known/i);
  });

  it("never says that reading wears out an SSD", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />, "io-ssd");
    const cost = await screen.findByTestId("read-cost");
    expect(cost).toHaveTextContent(/writes/i);
    expect(within(cost).queryByTestId("cost-share-integrity")).toBeNull();
    expect(cost.textContent).not.toMatch(/(reads?|reading)[^.]*(wear|wears|worn|wearing)/i);
    expect(cost.textContent).not.toMatch(/years? (left|remaining)/i);
  });

  it("sends only what changed", async () => {
    const api = mount(<AssuranceSettingsCard readOnly={false} />);
    const patch = vi.spyOn(api, "patchAssuranceSettings");
    const user = userEvent.setup();
    await user.selectOptions(await screen.findByRole("combobox", { name: "Priority" }), "integrity");
    expect(await screen.findByTestId("cost-integrity")).toHaveAttribute("data-selected", "true");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(patch).toHaveBeenCalledTimes(1));
    expect(patch).toHaveBeenCalledWith({ priority: "integrity" });
  });

  it("writes the rate and the budget in bytes", async () => {
    const api = mount(<AssuranceSettingsCard readOnly={false} />);
    const patch = vi.spyOn(api, "patchAssuranceSettings");
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Read rate limit" }), "20MB");
    await user.type(screen.getByRole("textbox", { name: "Daily read budget" }), "100GB");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(patch).toHaveBeenCalledTimes(1));
    expect(patch).toHaveBeenCalledWith({ scrubMaxReadRate: 20 * 1024 ** 2, scrubReadBudgetPerDay: 100 * 1024 ** 3 });
  });

  it("refuses a size it cannot read and keeps Save off", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />);
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Daily read budget" }), "lots");
    expect(await screen.findByRole("alert")).toHaveTextContent(/budget/i);
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("warns when the saved budget cannot cover the cadence", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />, "io-budget-short");
    expect(await screen.findByTestId("coverage-warning")).toHaveTextContent(/7d/);
  });

  it("says the figures are for the saved settings once the budget is edited", async () => {
    mount(<AssuranceSettingsCard readOnly={false} />);
    await userEvent.setup().type(await screen.findByRole("textbox", { name: "Daily read budget" }), "10GB");
    expect(await screen.findByTestId("cost-unsaved")).toBeInTheDocument();
  });
});

describe("#1825 a backup set's own policy chooses the same three", () => {
  it("a set's own priority wins and is sent, and the untouched rate and budget are not", async () => {
    const api = mount(<AssuranceSection setId={SET} readOnly={false} />);
    const patch = vi.spyOn(api, "patchBackupSetAssurance");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("radio", { name: "This set's own policy" }));
    await user.selectOptions(screen.getByRole("combobox", { name: "Priority" }), "integrity");
    expect(await screen.findByTestId("read-cost")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save policy" }));
    await waitFor(() => expect(patch).toHaveBeenCalledTimes(1));
    const body = patch.mock.calls[0][2];
    expect(body.priority).toBe("integrity");
    expect("scrubMaxReadRate" in body).toBe(false);
    expect("scrubReadBudgetPerDay" in body).toBe(false);
  });

  it("the rate and the budget stay deployment-wide readouts, with no field of their own", async () => {
    mount(<AssuranceSection setId={SET} readOnly={false} />);
    await userEvent.setup().click(await screen.findByRole("radio", { name: "This set's own policy" }));
    expect(screen.queryByRole("textbox", { name: "Read rate limit" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Daily read budget" })).toBeNull();
    const knobs = screen.getAllByTestId("host-knob").map((k) => k.textContent ?? "");
    expect(knobs.some((k) => /Deployment-wide.*Daily read budget/.test(k))).toBe(true);
  });

  it("a set that follows the deployment says which priority it resolves to", async () => {
    mount(<AssuranceSection setId={SET} readOnly={false} />);
    expect(await screen.findByTestId("resolved-policy")).toHaveTextContent(/priority drive life/i);
  });

  it("shows the server's cost for the enabled sets", async () => {
    mount(<AssuranceSection setId={SET} readOnly={false} />);
    await userEvent.setup().click(await screen.findByRole("radio", { name: "This set's own policy" }));
    const cost = await screen.findByTestId("read-cost");
    expect(cost).toHaveAttribute("data-local-bytes", String(686 * 1e9));
  });
});

describe("#1825 the Assurance page shows what was read", () => {
  it("lists bytes read today by operation", async () => {
    mount(<AssuranceReadsCard />);
    const byOp = await screen.findByTestId("reads-by-op");
    for (const op of ["reconcile", "scrub", "recovery_test", "validator", "transfer", "delete_gate"]) {
      expect(within(byOp).getByTestId("reads-op-" + op)).toBeInTheDocument();
    }
    expect(within(byOp).getByTestId("reads-op-scrub")).toHaveTextContent(/GB/);
  });

  it("shows the budget, what is left of it, and the coverage age per set", async () => {
    mount(<AssuranceReadsCard />);
    expect(await screen.findByTestId("reads-budget")).toHaveTextContent(/left/);
    expect(screen.getByTestId("reads-coverage-production/postgres-primary")).toHaveTextContent(/\d+d/);
    expect(screen.getByTestId("reads-last-full")).toBeInTheDocument();
  });

  it("says no budget is set when there is none", async () => {
    mount(<AssuranceReadsCard />, "io-no-budget");
    expect(await screen.findByTestId("reads-budget")).toHaveTextContent(/no daily budget/i);
    expect(screen.queryByTestId("reads-budget-warning")).toBeNull();
  });

  it("warns when the budget cannot cover the cadence", async () => {
    mount(<AssuranceReadsCard />, "io-budget-short");
    expect(await screen.findByTestId("reads-budget-warning")).toHaveTextContent(/cannot cover|can't cover/i);
  });

  it("warns on a set whose coverage is older than its cadence", async () => {
    mount(<AssuranceReadsCard />, "io-budget-short");
    expect(await screen.findByTestId("reads-coverage-production/postgres-primary")).toHaveAttribute("data-overdue", "true");
  });

  it("says since when the count started after midnight, and nothing when it did not", async () => {
    const api = createMockApi("default") as RetndApi;
    const base = await api.getAssuranceReads();
    const noon = new Date();
    noon.setHours(14, 5, 0, 0);
    api.getAssuranceReads = () => Promise.resolve({ ...base, generatedAt: new Date(noon.getTime() + 3_600_000).toISOString(), since: noon.toISOString() });
    const view = render(<MemoryRouter><ApiProvider api={api}><AssuranceReadsCard /></ApiProvider></MemoryRouter>);
    expect(await screen.findByRole("heading", { name: /since 14:05/ })).toBeInTheDocument();
    view.unmount();
    mount(<AssuranceReadsCard />);
    expect(await screen.findByRole("heading", { name: "Bytes read today" })).toBeInTheDocument();
  });

  it("says plainly when the server does not report reads", async () => {
    const api = createMockApi("default") as RetndApi;
    api.getAssuranceReads = () => Promise.reject(new Error("no route"));
    render(<MemoryRouter><ApiProvider api={api}><AssuranceReadsCard /></ApiProvider></MemoryRouter>);
    expect(await screen.findByTestId("reads-unavailable")).toBeInTheDocument();
  });
});
