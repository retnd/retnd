import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import type { Scenario } from "@shared/api/mock";
import { DrivesCard } from "./DrivesCard";

afterEach(cleanup);

async function show(scenario: Scenario = "default") {
  render(
    <MemoryRouter>
      <ApiProvider api={createMockApi(scenario)}>
        <DrivesCard />
      </ApiProvider>
    </MemoryRouter>
  );
  return screen.findByTestId("drives-card");
}

describe("the drives on the Assurance page (#1826)", () => {
  it("shows model, kind, lifetime reads and writes and operations for an NVMe drive", async () => {
    const card = await show();
    const nvme = await within(card).findByTestId("drive-nvme0");
    expect(nvme).toHaveTextContent("Samsung 990 PRO 1TB");
    expect(nvme).toHaveTextContent("NVMe");
    expect(nvme).toHaveTextContent("48.2 TB read");
    expect(nvme).toHaveTextContent("31.4 TB written");
    expect(nvme).toHaveTextContent("operations");
  });

  it("shows the rates and retnd's own share of them", async () => {
    const nvme = await within(await show()).findByTestId("drive-nvme0");
    expect(within(nvme).getByTestId("drive-rates")).toHaveTextContent(/retnd/i);
    expect(within(nvme).getByTestId("drive-rates")).toHaveTextContent("%");
  });

  it("shows wear, age, temperature and the drive's own verdict", async () => {
    const nvme = await within(await show()).findByTestId("drive-nvme0");
    expect(nvme).toHaveTextContent("Wear 5%");
    expect(nvme).toHaveTextContent("412 days powered on");
    expect(nvme).toHaveTextContent("41 °C");
    expect(nvme).toHaveTextContent("Health: passed");
  });

  it("shows the years left as 6.2 ± 1.1 with its basis in plain words", async () => {
    const nvme = await within(await show()).findByTestId("drive-nvme0");
    expect(within(nvme).getByTestId("drive-years")).toHaveTextContent("6.2 ± 1.1 years");
    expect(within(nvme).getByTestId("drive-basis")).toHaveTextContent(/weekly writes/i);
    expect(nvme).toHaveTextContent(/600 TBW/);
    expect(nvme).toHaveTextContent(/maker/i);
  });

  it("leaves the spread out for a drive with under four full weeks, and says so", async () => {
    const ssd = await within(await show()).findByTestId("drive-sda");
    expect(within(ssd).getByTestId("drive-years")).toHaveTextContent("3.4 years");
    expect(within(ssd).getByTestId("drive-years")).not.toHaveTextContent("±");
    expect(within(ssd).getByTestId("drive-basis")).toHaveTextContent(/fewer than four full weeks/i);
  });

  it("gives a hard disk its workload and no years", async () => {
    const hdd = await within(await show()).findByTestId("drive-sdb");
    expect(hdd).toHaveTextContent("38.4 TB");
    expect(hdd).toHaveTextContent("180 TB");
    expect(within(hdd).queryByTestId("drive-years")).toBeNull();
    expect(hdd).not.toHaveTextContent(/years left/i);
    expect(hdd).not.toHaveTextContent(/\d\s*years/i);
  });

  it("shows a virtual disk as not available and says why", async () => {
    const vd = await within(await show()).findByTestId("drive-vda");
    expect(vd).toHaveTextContent(/not available/i);
    expect(vd).toHaveTextContent(/virtual disk/i);
    expect(within(vd).queryByTestId("drive-years")).toBeNull();
  });

  it("never says that reading wears out flash", async () => {
    const card = await show();
    await within(card).findByTestId("drive-nvme0");
    expect(card.textContent ?? "").not.toMatch(/reads?\s+(wear|use up|shorten)/i);
    expect(card.textContent ?? "").not.toMatch(/wear(s)?\s+(out\s+)?from\s+reads?/i);
  });

  it("says what is missing and how to allow it when a device is not passed in", async () => {
    const card = await show("drives-missing");
    const nvme = await within(card).findByTestId("drive-nvme0");
    expect(nvme).toHaveTextContent(/missing/i);
    expect(within(nvme).getByTestId("drive-missing")).toHaveTextContent(/--device \/dev\/nvme0/);
    expect(within(nvme).queryByTestId("drive-years")).toBeNull();
    expect(nvme).not.toHaveTextContent("48.2 TB");
    expect(within(nvme).getByTestId("drive-rates")).toBeInTheDocument();
  });

  it("shows warnings for a drive near the end", async () => {
    const card = await show("drives-warning");
    expect(await within(card).findByTestId("drive-warning-nvme0")).toHaveTextContent(/less than a year/i);
  });

  it("says drives are off, and how to switch them on, for an install that configures none", async () => {
    const card = await show("drives-off");
    await waitFor(() => expect(card).toHaveTextContent(/not switched on/i));
    expect(card).toHaveTextContent(/drives\.devices/);
    expect(within(card).queryAllByTestId(/^drive-(?!missing)/)).toHaveLength(0);
  });

  it("shows retnd's own reads and writes of each drive since it started counting, and missing where it has not", async () => {
    const card = await show("default");
    const totals = await within(card).findAllByTestId("drive-retnd-totals");
    expect(totals[0]).toHaveTextContent(/Since 2026-12-01 retnd itself read/);
    expect(totals[0]).toHaveTextContent(/and wrote/);
  });

  it("says where to look when smartctl is not there", async () => {
    const card = await show("drives-no-smartctl");
    expect(await within(card).findByTestId("drives-smartctl")).toHaveTextContent("docs/drive-life.md");
    expect(within(card).getByTestId("drive-missing")).toHaveTextContent(/smartctl: missing/);
  });

  it("links to the cost comparison", async () => {
    const card = await show();
    expect(await within(card).findByRole("link", { name: /compare with storage prices/i })).toHaveAttribute("href", "/storage-costs");
  });
});