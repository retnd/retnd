import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { measureBorders, measureContrast, open, setTheme } from "./helpers";
const KEY = {
  provided: "xk-2026-11-02-a",
  stranded: "xk-2026-06-14-a",
  managedSuperseded: "mk-2026-09-03-a",
  externalSuperseded: "xk-2026-03-20-a",
  managedUnreachable: "mk-2026-05-05-a",
  managedRetired: "mk-2026-02-11-a"
} as const;

const SCENARIO = {
  rotation: "encryption-external-rotation",
  unchecked: "encryption-external-unchecked",
  writer: "encryption-external-writer",
  replace: "encryption-external-replace"
} as const;

const CARD = "[data-encryption-card]";

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.locator("tr[data-key-id]").first()).toBeVisible();
  return c;
}

const keyRow = (c: Locator, id: string) => c.locator('tr[data-key-id="' + id + '"]');

test.describe("#1516 three-states", () => {
  test("a superseded key reads Superseded and never Retired, and keeps its Retire button", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    for (const id of [KEY.managedSuperseded, KEY.externalSuperseded, KEY.managedUnreachable]) {
      const row = keyRow(c, id);
      await expect(row).toHaveAttribute("data-key-status", "superseded");
      await expect(row.locator("[data-key-state]")).toHaveText("Superseded");
      await expect(row.getByText("Retired", { exact: true })).toHaveCount(0);
      await expect(row.getByRole("button", { name: "Retire" })).toBeVisible();
    }
  });

  test("active and retired keys each read as their own word, and a retired key has no actions", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(keyRow(c, KEY.provided).locator("[data-key-state]")).toHaveText("Active");
    await expect(keyRow(c, KEY.stranded).locator("[data-key-state]")).toHaveText("Active");
    const retired = keyRow(c, KEY.managedRetired);
    await expect(retired.locator("[data-key-state]")).toHaveText("Retired");
    await expect(retired.getByRole("button")).toHaveCount(0);
  });

  test("each state carries its own sentence as text a screen reader reads", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(keyRow(c, KEY.provided).locator("[data-key-state-copy]")).toHaveText("New copies are written under this key.");
    await expect(keyRow(c, KEY.managedSuperseded).locator("[data-key-state-copy]")).toHaveText(
      "Nothing new is written under this key. Copies already under it stay readable."
    );
    await expect(keyRow(c, KEY.managedRetired).locator("[data-key-state-copy]")).toHaveText("Out of service. No active copy records it.");
  });

  test("after a rotation the previous managed key is Superseded, not Retired", async ({ page }) => {
    const c = await card(page, "encryption-confirmed");
    await c.getByRole("button", { name: "Rotate key" }).first().click();
    await page.getByRole("dialog", { name: "Rotate the managed key?" }).getByRole("button", { name: "Rotate key" }).click();
    const superseded = c.locator('tr[data-key-status="superseded"]');
    await expect(superseded).toHaveCount(1);
    await expect(superseded.locator("[data-key-state]")).toHaveText("Superseded");
    await expect(c.locator("[data-key-state]", { hasText: "Retired" })).toHaveCount(0);
    await expect(superseded.getByRole("button", { name: "Retire" })).toBeVisible();
  });

  test("the lifecycle scenario's superseded key reads Superseded too", async ({ page }) => {
    await open(page, "/settings", "encryption-suite-lifecycle");
    const c = page.locator(CARD);
    const row = c.locator('tr[data-key-status="superseded"]');
    await expect(row.locator("[data-key-state]")).toHaveText("Superseded");
  });
});

test.describe("#1516 holder-column", () => {
  test("the table is Keys, with a Holder column fed by the key's provider", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const table = c.getByRole("table", { name: "Keys" });
    await expect(table.getByRole("columnheader")).toHaveText(["Key", "Holder", "Created", "Status", "Copies", "Actions"]);
    await expect(c.getByRole("table", { name: "Managed keys" })).toHaveCount(0);
    await expect(keyRow(c, KEY.provided).getByRole("cell", { name: "External", exact: true })).toBeVisible();
    await expect(keyRow(c, KEY.managedSuperseded).getByRole("cell", { name: "Managed", exact: true })).toBeVisible();
  });

  test("a deployment with only a managed key shows Managed and nothing external", async ({ page }) => {
    const c = await card(page, "encryption-confirmed");
    await expect(c.locator("tr[data-key-id]").first().getByRole("cell", { name: "Managed", exact: true })).toBeVisible();
    await expect(c.locator("[data-kept-references]")).toHaveCount(0);
    await expect(c.getByRole("button", { name: /^Supersede/ })).toHaveCount(0);
  });
});

test.describe("#1516 resolvability-words", () => {
  test("not_checked reads not checked yet, with the sentence, and raises no missing-key banner", async ({ page }) => {
    const c = await card(page, SCENARIO.unchecked);
    const row = c.locator("tr[data-key-id]").first();
    await expect(row.locator("[data-key-state]")).toHaveText("Active");
    await expect(row).toContainText("not checked yet");
    await expect(row.locator("[data-key-check]")).toHaveText("not resolved yet: no backup cycle or alert pass has used this key");
    await expect(row).not.toContainText("does not resolve");
    await expect(c.getByText("A required key cannot be resolved")).toHaveCount(0);
  });

  test("a key that resolves says so with when it was checked", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(keyRow(c, KEY.provided).locator("[data-key-check]")).toContainText(/^resolves, checked /);
  });

  test("an unreachable key says it does not resolve and the banner names it", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const row = keyRow(c, KEY.managedUnreachable);
    await expect(row).toContainText("does not resolve");
    await expect(c.getByText("A required key cannot be resolved: " + KEY.managedUnreachable)).toBeVisible();
  });
});

test.describe("#1516 backlog-is-a-count", () => {
  test("the copies under a non-active key link to the Backups list filtered to it, with no per-copy chip", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const link = keyRow(c, KEY.managedSuperseded).getByRole("link", { name: "9 copies still under it" });
    await expect(link).toHaveAttribute("href", "/backups?key=" + KEY.managedSuperseded);
    await expect(keyRow(c, KEY.externalSuperseded).getByRole("link")).toHaveCount(0);
    await expect(keyRow(c, KEY.externalSuperseded).getByRole("cell", { name: "0 copies" })).toBeVisible();
  });

  test("an active key's count is plain, with no still-under-it wording", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(keyRow(c, KEY.provided).getByRole("link", { name: "31 copies" })).toBeVisible();
  });
});

test.describe("#1516 contrast-both-themes", () => {
  for (const theme of ["light", "dark"] as const) {
    test("every text pair and edge on the keys card meets AA in " + theme, async ({ page }) => {
      const c = await card(page, SCENARIO.rotation);
      await setTheme(page, theme);
      await expect(c.locator("[data-kept-references]")).toBeVisible();
      expect(await measureContrast(page, "1516 keys card " + theme, CARD)).toEqual([]);
      expect(await measureBorders(page, "1516 keys card " + theme, CARD + " .echip, " + CARD + " [data-key-state-kind], " + CARD + " [data-kept-references]")).toEqual([]);
    });
  }
});
