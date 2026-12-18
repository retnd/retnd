import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { BackupSetDetailPage } from "@shared/pages/BackupSetDetailPage";
import { ApiProvider } from "@shared/api/ApiContext";
import type { BackupSetRetention, RetndApi } from "@shared/api/contracts";
import { httpApi } from "@shared/api/client";
import { createMockApi } from "@shared/api/mock";
import { resetGraphForTests } from "@shared/state/graph";
import { backupSetPath } from "@shared/utilities/routes";

/**
 * Issue #1699's review: the per-set retention card has no control for
 * `selection` yet, so it has to carry what it does not display. It used
 * to drop the key on the way in (the mappers did not read it) and on the
 * way out (the submit built a policy without it), and the PUT route reads
 * an absent selection as overlapping. Saving the card therefore rewrote
 * `selection: additional` as overlapping, and the next confirmed apply
 * would have deleted every extra fallback additional keeps.
 *
 * These drive the real http client's mappers behind the real card, with
 * fetch answering only the retention sub-resource, so what is asserted
 * is the body that would reach the server and what the UI reads back.
 */

const CHAIN = [
  { name: "daily", granularity: "day", keep: 7 },
  { name: "weekly", granularity: "week", keep: 5 },
  { name: "monthly", granularity: "month", keep: 12 }
];

type WireTier = { name: string; granularity: string; keep: number };
type WireOverride = { selection?: string; tiers?: WireTier[]; timezone?: string };

function wireSettings(selection: string) {
  return {
    timezone: "Europe/Berlin",
    week_starts_on: "monday",
    protect_last_known_good: true,
    selection,
    tiers: CHAIN
  };
}

/** A fake retention sub-resource: GET answers the stored state, PUT
 *  stores the body as the set's own policy and answers it resolved,
 *  absent selection meaning overlapping, exactly as the server does. */
function fakeRetentionRoute(initial: { deployment: string; override?: WireOverride }) {
  let override = initial.override;
  const bodies: Record<string, unknown>[] = [];
  const answer = () => ({
    backup_set_id: "production/postgres-primary",
    is_override: override !== undefined,
    deployment: wireSettings(initial.deployment),
    effective: override
      ? { ...wireSettings(override.selection ?? "overlapping"), tiers: override.tiers ?? CHAIN }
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

function apiWithRealRetentionRoute() {
  const api: RetndApi = createMockApi();
  const answers: BackupSetRetention[] = [];
  api.getBackupSetRetention = httpApi.getBackupSetRetention;
  api.setBackupSetRetention = async (source, set, policy) => {
    const r = await httpApi.setBackupSetRetention(source, set, policy);
    answers.push(r);
    return r;
  };
  return { api, answers };
}

function renderDetail(api: RetndApi) {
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

describe("#1699: the retention card keeps a selection it does not display", () => {
  afterEach(() => {
    resetGraphForTests();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("reads the selection off the wire for a set's own policy and its effective one", async () => {
    const route = fakeRetentionRoute({ deployment: "overlapping", override: { selection: "additional", tiers: CHAIN } });
    vi.stubGlobal("fetch", route.fetchMock);

    const r = await httpApi.getBackupSetRetention("production", "postgres-primary");
    expect(r.override?.selection).toBe("additional");
    expect(r.effective.selection).toBe("additional");
    expect(r.deployment.selection).toBe("overlapping");
  });

  it("keeps selection: additional when a set's own policy is edited and saved", async () => {
    const route = fakeRetentionRoute({ deployment: "overlapping", override: { selection: "additional", tiers: CHAIN } });
    vi.stubGlobal("fetch", route.fetchMock);
    const { api, answers } = apiWithRealRetentionRoute();

    renderDetail(api);
    fireEvent.click(await screen.findByRole("button", { name: "Edit this set's policy" }));
    // An edit to a number the card does show. The selection is not on
    // the card at all, so nothing the operator did asked for it to change.
    const daily = await screen.findByRole("group", { name: "Tier 1" });
    fireEvent.change(within(daily).getByLabelText("Keep"), { target: { value: "8" } });
    fireEvent.click(screen.getByRole("button", { name: "Save this set's policy" }));

    await waitFor(() => expect(route.bodies).toHaveLength(1));
    expect(route.bodies[0].selection).toBe("additional");
    // And the answer round trips: what the server says is now in force is
    // what the next save starts from.
    await waitFor(() => expect(answers).toHaveLength(1));
    expect(answers[0].override?.selection).toBe("additional");
    expect(answers[0].effective.selection).toBe("additional");
  });

  it("gives an inheriting set its own policy under the selection it is retained under now", async () => {
    // The deployment counts additionally, and a set's own block does not
    // inherit the deployment's selection. Starting a policy from the
    // chain in force and saving it unchanged must not change how that
    // chain is counted.
    const route = fakeRetentionRoute({ deployment: "additional" });
    vi.stubGlobal("fetch", route.fetchMock);
    const { api, answers } = apiWithRealRetentionRoute();

    renderDetail(api);
    fireEvent.click(await screen.findByRole("button", { name: "Give this set its own policy" }));
    await screen.findByRole("group", { name: "Tier 3" });
    fireEvent.click(screen.getByRole("button", { name: "Save this set's policy" }));

    await waitFor(() => expect(route.bodies).toHaveLength(1));
    expect(route.bodies[0].selection).toBe("additional");
    await waitFor(() => expect(answers).toHaveLength(1));
    expect(answers[0].effective.selection).toBe("additional");
  });

  it("sends no selection key for a policy that never named one, so an overlapping file stays as it was", async () => {
    const route = fakeRetentionRoute({ deployment: "overlapping", override: { tiers: CHAIN } });
    vi.stubGlobal("fetch", route.fetchMock);
    const { api } = apiWithRealRetentionRoute();

    renderDetail(api);
    fireEvent.click(await screen.findByRole("button", { name: "Edit this set's policy" }));
    const daily = await screen.findByRole("group", { name: "Tier 1" });
    fireEvent.change(within(daily).getByLabelText("Keep"), { target: { value: "8" } });
    fireEvent.click(screen.getByRole("button", { name: "Save this set's policy" }));

    await waitFor(() => expect(route.bodies).toHaveLength(1));
    expect("selection" in route.bodies[0]).toBe(false);
  });
});

describe("#1699: the settings mappers carry the deployment's selection", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function settingsBody(selection: string) {
    return {
      retention: wireSettings(selection),
      capacity: { cap_bytes: 0, warning_free_bytes: 0, critical_free_bytes: 0, safety_margin_bytes: 0 },
      service: { poll_interval_seconds: 60 },
      mediums: [],
      schema: {
        storage: { verification_classes: [], medium_disclosure: "", retrieval_disclosure: "" },
        service: { min_poll_interval_seconds: 30 },
        retention: {
          granularities: [],
          window_units: [],
          tier_name_pattern: "^[a-z]+$",
          reserved_tier_name: "last_known_good",
          keep_max: 10000,
          period_days_max: 3650,
          default_tiers: []
        }
      }
    };
  }

  it("reads retention.selection from GET /settings", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({ ok: true, status: 200, headers: new Headers(), json: async () => settingsBody("additional") }))
    );
    const s = await httpApi.getSettings();
    expect(s.retention.selection).toBe("additional");
  });

  it("sends retention.selection on a PATCH only when the caller names it", async () => {
    const bodies: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_url: string, init?: RequestInit) => {
        bodies.push(JSON.parse(String(init?.body)) as Record<string, unknown>);
        return { ok: true, status: 200, headers: new Headers(), json: async () => settingsBody("additional") };
      })
    );
    const next = await httpApi.updateSettings({ retention: { selection: "additional" } });
    expect(bodies[0]).toEqual({ retention: { selection: "additional" } });
    expect(next.retention.selection).toBe("additional");

    await httpApi.updateSettings({ retention: { timezone: "UTC" } });
    expect(bodies[1]).toEqual({ retention: { timezone: "UTC" } });
  });
});
