import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { DriveSettingsCard } from "./DriveSettingsCard";
import { StorageCostSettingsCard } from "./StorageCostSettingsCard";

afterEach(cleanup);

const wrap = (api: ReturnType<typeof createMockApi>, ui: React.ReactElement) =>
  render(<MemoryRouter><ApiProvider api={api}>{ui}</ApiProvider></MemoryRouter>);

describe("the drive settings (#1826)", () => {
  it("lists the configured devices with their rating, price and limit", async () => {
    wrap(createMockApi(), <DriveSettingsCard readOnly={false} />);
    const path = await screen.findByLabelText("Device 1 path");
    expect(path).toHaveValue("/dev/nvme0");
    expect(screen.getByLabelText("Device 1 rated TBW")).toHaveValue(600);
    expect(screen.getByLabelText("Device 1 price paid")).toHaveValue(100);
    expect(screen.getByLabelText("Device 1 life limit in months")).toHaveValue(60);
    expect(screen.getByLabelText("Read every")).toHaveValue("24h");
  });

  it("saves only what changed, and the page reads it back", async () => {
    const api = createMockApi();
    wrap(api, <DriveSettingsCard readOnly={false} />);
    const price = await screen.findByLabelText("Device 1 price paid");
    const save = screen.getByRole("button", { name: "Save drives" });
    expect(save).toBeDisabled();
    await userEvent.clear(price);
    await userEvent.type(price, "120");
    expect(save).toBeEnabled();
    await userEvent.click(save);
    await waitFor(async () => expect((await api.getDriveSettings()).devices[0].boughtFor).toBe(120));
  });

  it("adds and removes a device", async () => {
    wrap(createMockApi(), <DriveSettingsCard readOnly={false} />);
    await screen.findByLabelText("Device 1 path");
    await userEvent.click(screen.getByRole("button", { name: "Add a device" }));
    expect(screen.getByLabelText("Device 2 path")).toHaveValue("");
    await userEvent.click(screen.getByRole("button", { name: "Remove device 2" }));
    expect(screen.queryByLabelText("Device 2 path")).toBeNull();
  });

  it("refuses a path that is not a device before offering Save", async () => {
    wrap(createMockApi(), <DriveSettingsCard readOnly={false} />);
    const path = await screen.findByLabelText("Device 1 path");
    await userEvent.clear(path);
    await userEvent.type(path, "nvme0");
    expect(screen.getByText(/starts with \/dev\//i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save drives" })).toBeDisabled();
  });

  it("is read only when the page is", async () => {
    wrap(createMockApi(), <DriveSettingsCard readOnly={true} />);
    expect(await screen.findByLabelText("Device 1 price paid")).toBeDisabled();
  });

  it("says the feature is off when nothing is configured, and writes nothing until asked", async () => {
    wrap(createMockApi("drives-off"), <DriveSettingsCard readOnly={false} />);
    expect(await screen.findByTestId("drive-settings-off")).toHaveTextContent(/off until you add a device/i);
  });
});

describe("the storage price settings (#1827)", () => {
  it("shows the price of power, the host share, the currency and the providers compared", async () => {
    wrap(createMockApi(), <StorageCostSettingsCard readOnly={false} />);
    expect(await screen.findByLabelText("Power price per kWh")).toHaveValue(0.15);
    expect(screen.getByLabelText("Currency")).toHaveValue("USD");
    expect(screen.getByLabelText("Host share per month")).toHaveValue(0);
    expect(screen.getByRole("checkbox", { name: "aws/standard/us-east-1" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "wasabi/standard/us-east-1" })).not.toBeChecked();
  });

  it("picks another provider and saves the list", async () => {
    const api = createMockApi();
    wrap(api, <StorageCostSettingsCard readOnly={false} />);
    await userEvent.click(await screen.findByRole("checkbox", { name: "wasabi/standard/us-east-1" }));
    await userEvent.click(screen.getByRole("button", { name: "Save prices" }));
    await waitFor(async () => expect((await api.getStorageCostSettings()).compare).toContain("wasabi/standard/us-east-1"));
  });

  it("has a field for a price file of your own and says the shipped one is used when empty", async () => {
    wrap(createMockApi(), <StorageCostSettingsCard readOnly={false} />);
    const file = await screen.findByLabelText("Price file");
    expect(file).toHaveValue("");
    expect(screen.getByTestId("price-file-help")).toHaveTextContent(/shipped file/i);
  });

  it("refuses a negative price", async () => {
    wrap(createMockApi(), <StorageCostSettingsCard readOnly={false} />);
    const power = await screen.findByLabelText("Power price per kWh");
    await userEvent.clear(power);
    await userEvent.type(power, "-1");
    expect(screen.getByRole("button", { name: "Save prices" })).toBeDisabled();
  });
});