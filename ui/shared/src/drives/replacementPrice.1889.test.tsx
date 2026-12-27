import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { DriveSettingsCard } from "./DriveSettingsCard";
import { StorageCostsPage } from "./StorageCostsPage";
import { fromWireDriveSettings } from "./wire";

afterEach(cleanup);

const wrap = (api: ReturnType<typeof createMockApi>, ui: React.ReactElement) =>
  render(<MemoryRouter><ApiProvider api={api}>{ui}</ApiProvider></MemoryRouter>);

async function ownDrive(api: ReturnType<typeof createMockApi>, model: RegExp) {
  wrap(api, <StorageCostsPage readOnly={false} />);
  const table = await screen.findByTestId("cost-table-all");
  const column = within(table).getAllByRole("columnheader").findIndex((h) => model.test(h.textContent ?? ""));
  return (row: RegExp) => within(within(table).getByRole("row", { name: row })).getAllByRole("cell")[column - 1];
}

describe("the replacement price on the Drives card (#1889)", () => {
  it("has a field of its own beside the price paid, and says which one the comparison uses", async () => {
    wrap(createMockApi(), <DriveSettingsCard readOnly={false} />);
    expect(await screen.findByLabelText("Device 1 replacement price")).toHaveValue(120);
    expect(screen.getByLabelText("Device 1 price paid")).toHaveValue(100);
    expect(screen.getByTestId("drive-price-help")).toHaveTextContent(/what a new drive like it costs today/i);
    expect(screen.getByTestId("drive-price-help")).toHaveTextContent(/the price paid is used/i);
  });

  it("saves the replacement price and leaves the price paid alone", async () => {
    const api = createMockApi();
    wrap(api, <DriveSettingsCard readOnly={false} />);
    const field = await screen.findByLabelText("Device 1 replacement price");
    await userEvent.clear(field);
    await userEvent.type(field, "149.99");
    await userEvent.click(screen.getByRole("button", { name: "Save drives" }));
    await waitFor(async () => expect((await api.getDriveSettings()).devices[0]).toMatchObject({ replacementPrice: 149.99, boughtFor: 100 }));
  });

  it("goes back to no replacement price when the field is emptied", async () => {
    const api = createMockApi();
    wrap(api, <DriveSettingsCard readOnly={false} />);
    await userEvent.clear(await screen.findByLabelText("Device 1 replacement price"));
    await userEvent.click(screen.getByRole("button", { name: "Save drives" }));
    await waitFor(async () => expect((await api.getDriveSettings()).devices[0]).toMatchObject({ replacementPrice: null, boughtFor: 100 }));
  });

  it("has nothing to save when the settings came over the wire and nobody touched them", async () => {
    const settings = fromWireDriveSettings({
      enabled: true, read_every_seconds: 86400,
      devices: [{ path: "/dev/nvme0", type: "", rated_tbw: 600, bought_for: 100, replacement_price: 120, currency: "USD", bought: "2025-03-01", life_limit_months: 60, watts: 5 }]
    });
    wrap({ ...createMockApi(), getDriveSettings: () => Promise.resolve(settings) }, <DriveSettingsCard readOnly={false} />);
    expect(await screen.findByLabelText("Device 1 replacement price")).toHaveValue(120);
    expect(screen.getByRole("button", { name: "Save drives" })).toBeDisabled();
  });

  it("refuses a negative one before offering Save", async () => {
    wrap(createMockApi(), <DriveSettingsCard readOnly={false} />);
    const field = await screen.findByLabelText("Device 1 replacement price");
    await userEvent.clear(field);
    await userEvent.type(field, "-1");
    expect(screen.getByRole("button", { name: "Save drives" })).toBeDisabled();
  });
});

describe("what an owned drive costs on the page (#1889)", () => {
  it("says how your own drives are priced", async () => {
    wrap(createMockApi(), <StorageCostsPage readOnly={false} />);
    const how = await screen.findByTestId("cost-own-drives");
    expect(how).toHaveTextContent(/what replacing them costs today, spread over the life they have, plus the electricity they use/i);
  });

  it("names both parts of the month, and they add up to it", async () => {
    const cell = await ownDrive(createMockApi(), /Samsung 990 PRO/);
    const month = cell(/^per month for everything/i);
    const parts = within(month).getAllByRole("listitem", { hidden: true }).map((li) => li.textContent ?? "");
    expect(parts).toHaveLength(2);
    expect(parts[0]).toMatch(/^Replacing the drive, spread over its life/);
    expect(parts[1]).toMatch(/^Power: /);
    const amount = (s: string) => Number(/([\d.]+) USD/.exec(s)?.[1]);
    expect(amount(parts[0]) + amount(parts[1])).toBeCloseTo(amount(month.querySelector("b")?.textContent ?? ""), 1);
    expect(cell(/^notes/i)).not.toHaveTextContent(/price paid/i);
  });

  it("says so when the price paid stands in for the replacement price", async () => {
    const api = createMockApi();
    const { devices } = await api.getDriveSettings();
    await api.patchDriveSettings({ devices: [{ ...devices[0], replacementPrice: null }] });
    const cell = await ownDrive(api, /Samsung 990 PRO/);
    expect(cell(/^notes/i)).toHaveTextContent(/the replacement price is not entered, so the price paid is used/i);
  });

  it("shows the month as at least the rest when the price of power is missing", async () => {
    const api = createMockApi();
    await api.patchStorageCostSettings({ powerPricePerKwh: null });
    const cell = await ownDrive(api, /Samsung 990 PRO/);
    const month = cell(/^per month for everything/i);
    expect(month.querySelector("b")).toHaveTextContent(/^at least [\d.]+ USD/);
    expect(month).toHaveTextContent(/Power: missing \(.*storage_costs\.power_price_per_kwh/);
    expect(cell(/^stored, per GB and month/i)).toHaveTextContent(/storage_costs\.power_price_per_kwh/);
  });
});
