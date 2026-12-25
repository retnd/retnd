import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { httpApi } from "@shared/api/client";
import type { WireDrive, WireDrivesResponse } from "@shared/api/generated/contract";
import { DrivesCard } from "./DrivesCard";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const hoursAgo = (h: number) => new Date(Date.now() - h * 3_600_000).toISOString();

async function showBody(body: WireDrivesResponse) {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, status: 200, headers: new Headers(), json: async () => body }));
  render(
    <MemoryRouter>
      <ApiProvider api={httpApi}>
        <DrivesCard />
      </ApiProvider>
    </MemoryRouter>
  );
  return screen.findByTestId("drives-card");
}

const drive = (extra: WireDrive): WireDrive => ({ id: "nvme0", model: "Test NVMe", kind: "nvme", path: "/dev/nvme0", sets: [], warnings: [], missing: [], ...extra });

describe("a drives response body to the text on screen (#1825)", () => {
  it("says how old the reading is from the drive's last_good_read_at", async () => {
    const card = await showBody({ enabled: true, reader: "smartctl", read_at: hoursAgo(3), drives: [drive({ last_good_read_at: hoursAgo(3) })], missing: [] });
    const line = await within(card).findByTestId("drive-reading-age");
    expect(line).toHaveTextContent("Reading taken 3 hours ago.");
  });

  it("warns, with the age of the figures, when the last attempt is newer than the reading", async () => {
    const card = await showBody({ enabled: true, reader: "smartctl", read_at: hoursAgo(1), drives: [drive({ last_good_read_at: hoursAgo(48) })], missing: [] });
    const line = await within(card).findByTestId("drive-reading-age");
    expect(line).toHaveTextContent(/did not give a reading/);
    expect(line).toHaveTextContent(/2 days ago/);
  });

  it("says no reading has worked for a drive whose last_good_read_at is null", async () => {
    const card = await showBody({ enabled: true, reader: "smartctl", read_at: hoursAgo(1), drives: [drive({ last_good_read_at: null })], missing: [] });
    expect(await within(card).findByTestId("drive-reading-age")).toHaveTextContent(/No reading has worked yet/);
  });
});
