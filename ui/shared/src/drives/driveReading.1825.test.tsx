import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import type { Scenario } from "@shared/api/mock";
import { fromWireDrives } from "./wire";
import { readingAgeLine } from "./driveText";
import { DrivesCard } from "./DrivesCard";

afterEach(cleanup);

const now = Date.parse("2026-12-25T12:00:00Z");

describe("the time of the reading a drive's figures come from (#1825, S11)", () => {
  it("reads last_good_read_at from the wire beside read_at", () => {
    const report = fromWireDrives({ enabled: true, reader: "smartctl", read_at: "2026-12-25T06:00:00Z", last_good_read_at: "2026-11-25T06:00:00Z", drives: [], missing: [] } as never);
    expect(report.readAt).toBe("2026-12-25T06:00:00Z");
    expect(report.lastGoodReadAt).toBe("2026-11-25T06:00:00Z");
  });

  it("leaves the field undefined when the server does not send it, so nothing is claimed", () => {
    expect(fromWireDrives({ enabled: true, reader: "smartctl", read_at: "2026-12-25T06:00:00Z", drives: [], missing: [] } as never).lastGoodReadAt).toBeUndefined();
  });

  it("says how old the reading is when the last attempt worked", () => {
    const line = readingAgeLine("2026-12-25T06:00:00Z", "2026-12-25T06:00:00Z", now);
    expect(line).toEqual({ text: "Reading taken 6 hours ago.", failed: false });
  });

  it("says the attempt failed and how old the figures are when the attempt is newer than the reading", () => {
    const line = readingAgeLine("2026-12-25T06:00:00Z", "2026-11-25T06:00:00Z", now);
    expect(line?.failed).toBe(true);
    expect(line?.text).toMatch(/last attempt, 6 hours ago, did not give a reading/);
    expect(line?.text).toMatch(/30 days ago/);
  });

  it("says no reading has worked when there never was one", () => {
    const line = readingAgeLine("2026-12-25T06:00:00Z", null, now);
    expect(line?.failed).toBe(true);
    expect(line?.text).toMatch(/no reading has worked/i);
  });

  it("says nothing before the first attempt", () => {
    expect(readingAgeLine(null, null, now)).toBeNull();
  });
});

describe("the drives card shows that reading's age (#1825, S11)", () => {
  async function show(scenario: Scenario) {
    render(
      <MemoryRouter>
        <ApiProvider api={createMockApi(scenario)}>
          <DrivesCard />
        </ApiProvider>
      </MemoryRouter>
    );
    return screen.findByTestId("drives-card");
  }

  it("puts the age of the reading on each drive that has one", async () => {
    const nvme = await within(await show("default")).findByTestId("drive-nvme0");
    expect(within(nvme).getByTestId("drive-reading-age")).toHaveTextContent(/Reading taken .* ago/);
    expect(within(nvme).getByTestId("drive-reading-age")).not.toHaveAttribute("role");
  });

  it("warns on a drive whose latest attempt failed, with the age of the figures it still shows", async () => {
    const nvme = await within(await show("drives-stale")).findByTestId("drive-nvme0");
    const line = within(nvme).getByTestId("drive-reading-age");
    expect(line).toHaveAttribute("role", "status");
    expect(line).toHaveTextContent(/did not give a reading/);
    expect(line).toHaveTextContent(/days ago/);
  });

  it("leaves a virtual disk without a reading line", async () => {
    const vd = await within(await show("default")).findByTestId("drive-vda");
    expect(within(vd).queryByTestId("drive-reading-age")).toBeNull();
  });
});
