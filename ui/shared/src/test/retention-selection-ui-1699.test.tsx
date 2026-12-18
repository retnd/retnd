import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { RetentionPolicyCard } from "@shared/pages/RetentionPolicyCard";
import { BackupSetDetailPage } from "@shared/pages/BackupSetDetailPage";
import { BackupDefaultsPage } from "@shared/pages/BackupDefaultsPage";
import * as chain from "@shared/pages/retentionChain";
import { ApiProvider } from "@shared/api/ApiContext";
import { RetndError } from "@shared/api/contracts";
import type { AppSettings, RetndApi, UpdateSettingsRequest } from "@shared/api/contracts";
import { httpApi } from "@shared/api/client";
import { createMockApi } from "@shared/api/mock";
import { PlatformProvider } from "@shared/platform/PlatformContext";
import { genericBridge } from "../../../../apps/generic/frontend/platform";
import { resetGraphForTests } from "@shared/state/graph";
import { backupSetPath } from "@shared/utilities/routes";

/**
 * Issue #1699, the web form for selection: additional.
 *
 * The engine and the wiring are on main (#1709, #1710). What was missing is
 * a way to see and choose the selection from the forms, and the review of
 * #1710 found the trap that follows from not having one: on an additional
 * policy the chain editor still offers Window unit, and "Restore default
 * chain" writes the overlapping default (weekly with window_unit: month), so
 * a save is refused for a selection the operator could not see.
 *
 * The server's refusal is modelled here by serverUpdate, in the words
 * core/internal/config uses, because a fixture that accepted the pair would
 * let the form ship a save the real service rejects.
 */

const OLDER = "Tiers share backups (older behaviour)";
const OWN = "Each tier keeps its own backups";

const SCHEMA: AppSettings["schema"]["retention"] = {
  granularities: ["day", "week", "month", "quarter", "half_year", "year", "days"],
  windowUnits: ["day", "week", "month", "quarter", "half_year", "year"],
  tierNamePattern: "^[a-z][a-z0-9_]*$",
  reservedTierName: "last_known_good",
  keepMax: 10000,
  periodDaysMax: 3650,
  defaultTiers: [
    { name: "daily", granularity: "day", keep: 7 },
    { name: "weekly", granularity: "week", keep: 3, windowUnit: "month" },
    { name: "monthly", granularity: "month", keep: 12 }
  ],
  selections: ["overlapping", "additional"],
  recommendedSelection: "additional",
  recommendedTiers: [
    { name: "daily", granularity: "day", keep: 7 },
    { name: "weekly", granularity: "week", keep: 5 },
    { name: "monthly", granularity: "month", keep: 12 }
  ]
};

const STORAGE: AppSettings["schema"]["storage"] = {
  verificationClasses: [],
  mediumDisclosure: "Backups that only this tier keeps will live only on that storage medium.",
  retrievalDisclosure: "Reading a copy back off a storage medium is billed by your provider."
};

function settingsFixture(retention: Partial<AppSettings["retention"]>, schema = SCHEMA): AppSettings {
  return {
    retention: {
      timezone: "Europe/Berlin",
      weekStartsOn: "monday",
      protectLastKnownGood: true,
      tiers: [
        { name: "daily", granularity: "day", keep: 7, medium: "local" },
        { name: "weekly", granularity: "week", keep: 5, medium: "local" },
        { name: "monthly", granularity: "month", keep: 12, medium: "local" }
      ],
      selection: "additional",
      ...retention
    },
    capacity: { capBytes: 0, warningFreeBytes: 0, criticalFreeBytes: 0, safetyMarginBytes: 0, backupRoot: "/data/backups", backupRootConfigured: false },
    service: { pollIntervalSeconds: 900 },
    mediums: [],
    schema: { retention: schema, storage: STORAGE, service: { minPollIntervalSeconds: 60 } }
  };
}

const OVERLAPPING_LEGACY = settingsFixture({
  selection: undefined,
  tiers: [
    { name: "daily", granularity: "day", keep: 7, medium: "local" },
    { name: "weekly", granularity: "week", keep: 3, windowUnit: "month", medium: "local" },
    { name: "monthly", granularity: "month", keep: 12, medium: "local" }
  ]
});

function serverUpdate(current: AppSettings, req: UpdateSettingsRequest): Promise<AppSettings> {
  const next = structuredClone(current);
  const r = req.retention ?? {};
  if (r.selection !== undefined) next.retention.selection = r.selection;
  if (r.tiers !== undefined) next.retention.tiers = r.tiers.map((t) => ({ ...t }));
  if (next.retention.selection === "additional" && next.retention.tiers.some((t) => t.windowUnit)) {
    return Promise.reject(
      new RetndError({
        code: "INVALID_REQUEST",
        message: 'retention.tiers[1]: window_unit has no meaning under selection "additional", where keep is a number of backups rather than a look-back window; remove it',
        correlationId: "cid_window_unit"
      })
    );
  }
  return Promise.resolve(next);
}

function renderCard(initial: AppSettings) {
  let current = initial;
  const updateSettings = vi.fn(async (req: UpdateSettingsRequest) => {
    current = await serverUpdate(current, req);
    return structuredClone(current);
  });
  const api: RetndApi = { ...createMockApi(), getSettings: () => Promise.resolve(structuredClone(current)), updateSettings };
  render(
    <MemoryRouter>
      <ApiProvider api={api}>
        <PlatformProvider bridge={genericBridge}>
          <RetentionPolicyCard readOnly={false} />
        </PlatformProvider>
      </ApiProvider>
    </MemoryRouter>
  );
  return { updateSettings };
}

const tier = (n: number) => within(screen.getByRole("group", { name: "Tier " + n }));
const save = () => screen.getByRole("button", { name: "Save retention policy" });
const own = () => screen.getByRole("radio", { name: OWN }) as HTMLInputElement;
const older = () => screen.getByRole("radio", { name: OLDER }) as HTMLInputElement;
const summary = () => screen.queryByTestId("retention-selection-summary");

beforeEach(() => resetGraphForTests());
afterEach(() => {
  cleanup();
  resetGraphForTests();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("#1699 the summary of an additional chain", () => {
  it("adds up what the tiers keep and names each one", () => {
    expect(
      chain.selectionSummary([
        { name: "daily", keep: 7 },
        { name: "weekly", keep: 5 },
        { name: "monthly", keep: 12 }
      ])
    ).toBe("Up to 24 restore points: 7 daily + 5 weekly + 12 monthly");
  });

  it("says nothing while any tier's keep is not a whole number of at least one", () => {
    expect(chain.selectionSummary([{ name: "daily", keep: 7 }, { name: "weekly", keep: Number.NaN }])).toBeNull();
    expect(chain.selectionSummary([{ name: "daily", keep: 0 }])).toBeNull();
  });

  it("drops the window unit of every tier once the policy is additional, and only then", () => {
    const draft = chain.toDraft({ name: "weekly", granularity: "week", keep: 3, windowUnit: "month", medium: "local" });
    expect(chain.toTierSetting(draft, "additional").windowUnit).toBeUndefined();
    expect(chain.toTierSetting(draft, "overlapping").windowUnit).toBe("month");
    expect(chain.toTierSetting(draft).windowUnit).toBe("month");
  });
});

describe("#1699 the Settings retention form shows the selection", () => {
  it("puts the control above the tier list with the stored selection chosen", async () => {
    renderCard(settingsFixture({}));
    await screen.findByRole("group", { name: "Tier 1" });

    expect(own().checked).toBe(true);
    expect(older().checked).toBe(false);
    const group = screen.getByRole("radiogroup");
    expect(
      group.compareDocumentPosition(screen.getByRole("group", { name: "Tier 1" })) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();
  });

  it("hides Window unit, counts Keep in backups and prints the summary line in additional mode", async () => {
    renderCard(settingsFixture({}));
    await screen.findByRole("group", { name: "Tier 1" });

    for (const n of [1, 2, 3]) expect(tier(n).queryByLabelText("Window unit")).toBeNull();
    expect(tier(1).getByLabelText("Keep")).toHaveAccessibleDescription(/number of backups/i);
    expect(summary()?.textContent).toBe("Up to 24 restore points: 7 daily + 5 weekly + 12 monthly");
  });

  it("follows an edit to a keep in the summary", async () => {
    renderCard(settingsFixture({}));
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.change(tier(1).getByLabelText("Keep"), { target: { value: "8" } });
    expect(summary()?.textContent).toBe("Up to 25 restore points: 8 daily + 5 weekly + 12 monthly");
  });

  it("shows the older behaviour with Window unit and no summary, and the choice brings them back", async () => {
    renderCard(OVERLAPPING_LEGACY);
    await screen.findByRole("group", { name: "Tier 1" });

    expect(older().checked).toBe(true);
    expect(summary()).toBeNull();
    expect((tier(2).getByLabelText("Window unit") as HTMLSelectElement).value).toBe("month");

    fireEvent.click(own());
    expect(own().checked).toBe(true);
    expect(tier(2).queryByLabelText("Window unit")).toBeNull();
    expect(summary()?.textContent).toBe("Up to 22 restore points: 7 daily + 3 weekly + 12 monthly");

    fireEvent.click(older());
    expect((tier(2).getByLabelText("Window unit") as HTMLSelectElement).value).toBe("month");
    expect(summary()).toBeNull();
  });
});

describe("#1699 what the Settings form sends", () => {
  it("restores the recommended chain on an additional policy, keeps additional, and never sends window_unit with it", async () => {
    const { updateSettings } = renderCard(
      settingsFixture({
        tiers: [{ name: "annual", granularity: "year", keep: 5, medium: "local" }]
      })
    );
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.click(screen.getByRole("button", { name: "Restore default chain" }));
    expect((tier(2).getByLabelText("Keep") as HTMLInputElement).value).toBe("5");
    expect(tier(2).queryByLabelText("Window unit")).toBeNull();
    expect(own().checked).toBe(true);

    fireEvent.click(save());
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    const retention = updateSettings.mock.calls[0][0].retention;
    expect(retention?.selection).toBe("additional");
    expect(retention?.tiers?.map((t) => [t.name, t.keep, t.windowUnit])).toEqual([
      ["daily", 7, undefined],
      ["weekly", 5, undefined],
      ["monthly", 12, undefined]
    ]);
    expect(await screen.findByText(/Retention policy saved/)).toBeTruthy();
  });

  it("falls back to the served default chain without its window units when the server names no recommended chain", async () => {
    const { updateSettings } = renderCard(
      settingsFixture(
        { tiers: [{ name: "annual", granularity: "year", keep: 5, medium: "local" }] },
        { ...SCHEMA, recommendedTiers: undefined, recommendedSelection: undefined, selections: undefined }
      )
    );
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.click(screen.getByRole("button", { name: "Restore default chain" }));
    fireEvent.click(save());

    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    const retention = updateSettings.mock.calls[0][0].retention;
    expect(retention?.selection).toBe("additional");
    expect(retention?.tiers?.every((t) => t.windowUnit === undefined)).toBe(true);
    expect(await screen.findByText(/Retention policy saved/)).toBeTruthy();
  });

  it("still restores the overlapping default, window unit and all, on an overlapping policy", async () => {
    const { updateSettings } = renderCard(
      settingsFixture({ selection: undefined, tiers: [{ name: "annual", granularity: "year", keep: 5, medium: "local" }] })
    );
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.click(screen.getByRole("button", { name: "Restore default chain" }));
    expect((tier(2).getByLabelText("Window unit") as HTMLSelectElement).value).toBe("month");
    fireEvent.click(save());

    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    const retention = updateSettings.mock.calls[0][0].retention;
    expect(retention).not.toHaveProperty("selection");
    expect(retention?.tiers?.map((t) => [t.name, t.keep, t.windowUnit])).toEqual([
      ["daily", 7, undefined],
      ["weekly", 3, "month"],
      ["monthly", 12, undefined]
    ]);
  });

  it("switches an overlapping chain to additional with the selection named and the window units gone", async () => {
    const { updateSettings } = renderCard(OVERLAPPING_LEGACY);
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.click(own());
    fireEvent.click(save());

    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    const retention = updateSettings.mock.calls[0][0].retention;
    expect(retention?.selection).toBe("additional");
    expect(retention?.tiers?.map((t) => [t.name, t.keep, t.windowUnit])).toEqual([
      ["daily", 7, undefined],
      ["weekly", 3, undefined],
      ["monthly", 12, undefined]
    ]);
    expect(await screen.findByText(/Retention policy saved/)).toBeTruthy();
  });

  it("switches additional back to overlapping by naming only the selection", async () => {
    const { updateSettings } = renderCard(settingsFixture({}));
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.click(older());
    fireEvent.click(save());

    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    expect(updateSettings.mock.calls[0][0].retention).toEqual({ selection: "overlapping" });
  });

  it("names the selection beside a chain edit on an additional policy", async () => {
    const { updateSettings } = renderCard(settingsFixture({}));
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.change(tier(1).getByLabelText("Keep"), { target: { value: "9" } });
    fireEvent.click(save());

    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    const retention = updateSettings.mock.calls[0][0].retention;
    expect(retention?.selection).toBe("additional");
    expect(retention?.tiers?.map((t) => t.keep)).toEqual([9, 5, 12]);
  });

  it("sends no selection for a file that never named one, whatever else is edited", async () => {
    const { updateSettings } = renderCard(OVERLAPPING_LEGACY);
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.change(tier(1).getByLabelText("Keep"), { target: { value: "8" } });
    fireEvent.click(save());

    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    expect(updateSettings.mock.calls[0][0].retention).not.toHaveProperty("selection");
  });

  it("has nothing to save until the selection actually differs", async () => {
    renderCard(settingsFixture({}));
    await screen.findByRole("group", { name: "Tier 1" });

    expect(save()).toBeDisabled();
    fireEvent.click(older());
    expect(save()).toBeEnabled();
    fireEvent.click(own());
    expect(save()).toBeDisabled();
  });
});

type WireTier = { name: string; granularity: string; keep: number; window_unit?: string };
type WireOverride = { selection?: string; tiers?: WireTier[]; timezone?: string };

const WIRE_CHAIN: WireTier[] = [
  { name: "daily", granularity: "day", keep: 7 },
  { name: "weekly", granularity: "week", keep: 3, window_unit: "month" },
  { name: "monthly", granularity: "month", keep: 12 }
];

function wireSettings(selection: string, tiers = WIRE_CHAIN) {
  return { timezone: "Europe/Berlin", week_starts_on: "monday", protect_last_known_good: true, selection, tiers };
}

function fakeRetentionRoute(initial: { deployment: string; override?: WireOverride }) {
  let override = initial.override;
  const bodies: Record<string, unknown>[] = [];
  const answer = () => ({
    backup_set_id: "production/postgres-primary",
    is_override: override !== undefined,
    deployment: wireSettings(initial.deployment),
    effective: override
      ? { ...wireSettings(override.selection ?? "overlapping", override.tiers ?? WIRE_CHAIN) }
      : wireSettings(initial.deployment),
    ...(override ? { override } : {})
  });
  const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
    if ((init?.method ?? "GET") === "PUT") {
      const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
      bodies.push(body);
      override = body as WireOverride;
    }
    return { ok: true, status: 200, headers: new Headers(), json: async () => answer() };
  });
  return { fetchMock, bodies };
}

function renderDetail(route: ReturnType<typeof fakeRetentionRoute>) {
  vi.stubGlobal("fetch", route.fetchMock);
  const api: RetndApi = createMockApi();
  api.getBackupSetRetention = httpApi.getBackupSetRetention;
  api.setBackupSetRetention = httpApi.setBackupSetRetention;
  return render(
    <MemoryRouter initialEntries={[backupSetPath("production", "postgres-primary")]}>
      <ApiProvider api={api}>
        <Routes>
          <Route path="/sets/:source/:set" element={<BackupSetDetailPage readOnly={false} />} />
        </Routes>
      </ApiProvider>
    </MemoryRouter>
  );
}

describe("#1699 the per-set retention editor shows and sends the selection", () => {
  it("shows an additional policy's selection above its tiers, with no window unit", async () => {
    renderDetail(fakeRetentionRoute({ deployment: "overlapping", override: { selection: "additional", tiers: [WIRE_CHAIN[0], { ...WIRE_CHAIN[1], keep: 5, window_unit: undefined }, WIRE_CHAIN[2]] } }));
    fireEvent.click(await screen.findByRole("button", { name: "Edit this set's policy" }));
    await screen.findByRole("group", { name: "Tier 1" });

    expect(own().checked).toBe(true);
    for (const n of [1, 2, 3]) expect(tier(n).queryByLabelText("Window unit")).toBeNull();
    expect(summary()?.textContent).toBe("Up to 24 restore points: 7 daily + 5 weekly + 12 monthly");
  });

  it("gives a policy that never named a selection additional on request, without its window units", async () => {
    const route = fakeRetentionRoute({ deployment: "overlapping", override: { tiers: WIRE_CHAIN } });
    renderDetail(route);
    fireEvent.click(await screen.findByRole("button", { name: "Edit this set's policy" }));
    await screen.findByRole("group", { name: "Tier 1" });
    expect(older().checked).toBe(true);

    fireEvent.click(own());
    fireEvent.click(screen.getByRole("button", { name: "Save this set's policy" }));

    await waitFor(() => expect(route.bodies).toHaveLength(1));
    expect(route.bodies[0].selection).toBe("additional");
    expect((route.bodies[0].tiers as WireTier[]).map((t) => t.window_unit)).toEqual([undefined, undefined, undefined]);
  });

  it("names overlapping when a set that declared additional is switched back", async () => {
    const route = fakeRetentionRoute({ deployment: "overlapping", override: { selection: "additional", tiers: [WIRE_CHAIN[0], { ...WIRE_CHAIN[1], keep: 5, window_unit: undefined }, WIRE_CHAIN[2]] } });
    renderDetail(route);
    fireEvent.click(await screen.findByRole("button", { name: "Edit this set's policy" }));
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.click(older());
    fireEvent.click(screen.getByRole("button", { name: "Save this set's policy" }));

    await waitFor(() => expect(route.bodies).toHaveLength(1));
    expect(route.bodies[0].selection).toBe("overlapping");
  });

  it("starts a set's first policy on the deployment's additional selection and keeps it visible", async () => {
    const route = fakeRetentionRoute({ deployment: "additional" });
    renderDetail(route);
    fireEvent.click(await screen.findByRole("button", { name: "Give this set its own policy" }));
    await screen.findByRole("group", { name: "Tier 3" });

    expect(own().checked).toBe(true);
  });

  it("sends no selection for a policy that never named one", async () => {
    const route = fakeRetentionRoute({ deployment: "overlapping", override: { tiers: WIRE_CHAIN } });
    renderDetail(route);
    fireEvent.click(await screen.findByRole("button", { name: "Edit this set's policy" }));
    await screen.findByRole("group", { name: "Tier 1" });

    fireEvent.change(tier(1).getByLabelText("Keep"), { target: { value: "8" } });
    fireEvent.click(screen.getByRole("button", { name: "Save this set's policy" }));

    await waitFor(() => expect(route.bodies).toHaveLength(1));
    expect("selection" in route.bodies[0]).toBe(false);
  });
});

describe("#1699 the displays of a policy name the selection", () => {
  function renderDefaults(settings: AppSettings) {
    const api: RetndApi = { ...createMockApi(), getSettings: () => Promise.resolve(settings) };
    render(
      <MemoryRouter>
        <ApiProvider api={api}>
          <BackupDefaultsPage readOnly={false} />
        </ApiProvider>
      </MemoryRouter>
    );
  }

  it("Backup defaults says each tier keeps its own backups, with the sum, under additional", async () => {
    renderDefaults(settingsFixture({}));
    const heading = await screen.findByRole("heading", { name: "Retention defaults" });
    const card = heading.closest("section") as HTMLElement;
    await within(card).findByText(OWN);
    expect(within(card).getByText("Up to 24 restore points: 7 daily + 5 weekly + 12 monthly")).toBeTruthy();
  });

  it("Backup defaults reads as it did under overlapping", async () => {
    renderDefaults(OVERLAPPING_LEGACY);
    const heading = await screen.findByRole("heading", { name: "Retention defaults" });
    const card = heading.closest("section") as HTMLElement;
    await within(card).findByText("weekly");
    expect(within(card).queryByText(OWN)).toBeNull();
    expect(within(card).queryByText(/restore points/)).toBeNull();
  });

  it("the set page's policy sentences count backups under additional", async () => {
    renderDetail(fakeRetentionRoute({ deployment: "additional" }));
    expect((await screen.findAllByText(/keeps 3 weekly backups/)).length).toBeGreaterThan(0);
    expect((await screen.findAllByText(OWN)).length).toBeGreaterThan(0);
    expect(screen.queryAllByText(/look-back/).length).toBe(0);
  });
});

