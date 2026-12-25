import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { measureContrast, measureEdges, open, setTheme } from "./helpers";

const CARD = "[data-encryption-card]";

const SCENARIO = {
  managed: "encryption-confirmed",
  managedLeftBehind: "encryption-external-managed-active",
  rotation: "encryption-external-rotation",
  unchecked: "encryption-external-unchecked"
} as const;

const KEY = {
  managed: "mk-2026-11-09-a",
  managedLeftBehind: "mk-2026-12-10-a",
  external: "xk-2026-11-02-a",
  unchecked: "xk-2026-12-17-a"
} as const;

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.getByRole("table", { name: "Keys" })).toBeVisible();
  return c;
}

const chip = (c: Locator) => c.locator(".card__header [data-echip]");
const facts = (c: Locator) => c.locator("dl").first();
const cell = (c: Locator, label: string) =>
  facts(c)
    .locator("> div")
    .filter({ has: c.page().locator("dt", { hasText: new RegExp("^" + label + "$") }) })
    .locator("dd");

async function switchTo(page: Page, c: Locator, source: "File" | "Environment variable" | "Command", field: string, text: string) {
  await c.getByRole("button", { name: "Use an external key reference instead" }).click();
  const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
  await dlg.getByRole("radio", { name: source, exact: true }).check();
  await dlg.getByRole("textbox", { name: field }).fill(text);
  expect(await page.locator(".fieldhelp__pop:not([hidden]), .tooltip__pop:not([hidden])").count(), "a help pop-up is up over the dialog when Save is clicked").toBe(0);
  await dlg.getByRole("button", { name: "Save reference" }).click();
  await expect(dlg).toBeHidden();
}

test.describe("#1516 the card header names the key holder in force", () => {
  test("a managed provider reads Managed key active with the managed key's own id", async ({ page }) => {
    const c = await card(page, SCENARIO.managed);
    await expect(chip(c)).toHaveAttribute("data-state", "key-active");
    await expect(chip(c)).toContainText("Managed key active");
    await expect(cell(c, "Key")).toHaveText(KEY.managed);
    await expect(cell(c, "Recovery bundle")).toBeVisible();
  });

  test("an external file in force says so, with the external key's id, even while a managed key is still Active", async ({ page }) => {
    const c = await card(page, SCENARIO.managedLeftBehind);
    await expect(c.locator('tr[data-key-id="' + KEY.managedLeftBehind + '"] [data-key-state]')).toHaveText("Active");
    await expect(chip(c)).toHaveAttribute("data-state", "key-external-file");
    await expect(chip(c)).toContainText("External key file active");
    await expect(c.locator(".card__header")).not.toContainText("Managed key active");
    await expect(cell(c, "Key holder")).toHaveText("file /etc/retnd/keys/age-2026.txt");
    await expect(cell(c, "Key")).toHaveText(KEY.external);
    await expect(facts(c)).not.toContainText(KEY.managedLeftBehind);
    await expect(cell(c, "Created")).toBeVisible();
    await expect(cell(c, "Recovery bundle")).toHaveCount(0);
  });

  test("an external file with no managed key at all still draws the chip", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(chip(c)).toHaveAttribute("data-state", "key-external-file");
    await expect(chip(c)).toContainText("External key file active");
    await expect(cell(c, "Key")).toHaveText(KEY.external);
  });

  test("an external reference nothing has resolved yet says it is not checked, and is not drawn green", async ({ page }) => {
    const c = await card(page, SCENARIO.unchecked);
    await expect(chip(c)).toHaveAttribute("data-state", "key-external-unchecked");
    await expect(chip(c)).toHaveText("External key not checked yet");
    await expect(cell(c, "Key holder")).toHaveText("env RETND_KEY_2027");
    await expect(cell(c, "Key")).toHaveText(KEY.unchecked + " (not resolved yet)");
    await expect(cell(c, "Recovery bundle")).toHaveCount(0);
  });

  for (const flow of [
    { name: "an environment variable", source: "Environment variable", field: "Variable name", text: "RETND_COPY_KEY", holder: "env RETND_COPY_KEY", state: "key-external-env" },
    { name: "a command", source: "Command", field: "Executable", text: "/usr/local/bin/fetch-key", holder: "command /usr/local/bin/fetch-key", state: "key-external-command" },
    { name: "a file", source: "File", field: "Path to the key file", text: "/etc/retnd/keys/age-2027.txt", holder: "file /etc/retnd/keys/age-2027.txt", state: "key-external-file" }
  ] as const) {
    test("switching from the managed key to " + flow.name + " stops the header claiming a managed key", async ({ page }) => {
      const c = await card(page, SCENARIO.managed);
      await expect(chip(c)).toContainText("Managed key active");
      await switchTo(page, c, flow.source, flow.field, flow.text);
      await expect(cell(c, "Key holder")).toHaveText(flow.holder);
      await expect(chip(c)).toHaveAttribute("data-state", flow.state);
      await expect(c.locator(".card__header")).not.toContainText("Managed key active");
      await expect(facts(c)).not.toContainText(KEY.managed);
      await expect(cell(c, "Key")).toHaveText(/^xk-/);
      await expect(cell(c, "Created")).toHaveText("no copy written under it yet");
      await expect(cell(c, "Recovery bundle")).toHaveCount(0);
    });
  }
});

test.describe("#1516 the Keys table does not say a managed key left Active is still written to", () => {
  test("a managed key left Active under an external file says nothing new is written under it", async ({ page }) => {
    const c = await card(page, SCENARIO.managedLeftBehind);
    const left = c.locator('tr[data-key-id="' + KEY.managedLeftBehind + '"]');
    await expect(left.locator("[data-key-state]")).toHaveText("Active");
    await expect(left.locator("[data-key-state-copy]")).toHaveText("Nothing new is written under this key while an external key reference is in force. Copies already under it stay readable.");
    await expect(c.locator('tr[data-key-id="' + KEY.external + '"] [data-key-state-copy]')).toHaveText("New copies are written under this key.");
  });

  test("a managed provider's Active key still says new copies are written under it", async ({ page }) => {
    const c = await card(page, SCENARIO.managed);
    await expect(c.locator('tr[data-key-id="' + KEY.managed + '"] [data-key-state-copy]')).toHaveText("New copies are written under this key.");
  });
});

test.describe("#1516 the chip's tooltip says what is true for the provider", () => {
  test("a managed key's chip explains the managed key", async ({ page }) => {
    const c = await card(page, SCENARIO.managed);
    await chip(c).hover();
    const pop = page.locator(".tooltip__pop:visible");
    await expect(pop).toContainText("This deployment created the key");
    await expect(pop).not.toContainText("you named");
  });

  test("an external file's chip says new copies are written under the key the file yields, and a managed key still opens the old ones", async ({ page }) => {
    const c = await card(page, SCENARIO.managedLeftBehind);
    await chip(c).hover();
    const pop = page.locator(".tooltip__pop:visible");
    await expect(pop).toContainText("New copies are written under the key the file you named yields");
    await expect(pop).toContainText("still opens the copies already written under it");
    await expect(pop).not.toContainText("This deployment created the key");
  });

  test("an unchecked reference's chip says nothing has confirmed it resolves", async ({ page }) => {
    const c = await card(page, SCENARIO.unchecked);
    await chip(c).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("nothing has confirmed that it resolves");
  });
});

test.describe("#1516 the new chips meet WCAG AA in both themes", () => {
  for (const theme of ["light", "dark"] as const) {
    test("text, fill and edge of each external chip, " + theme, async ({ page }) => {
      const c = await card(page, SCENARIO.managedLeftBehind);
      await setTheme(page, theme);
      const states = ["key-external-file", "key-external-env", "key-external-command", "key-external", "key-external-unchecked", "key-external-unreachable"];
      for (const state of states) {
        await chip(c).evaluate((el, s) => el.setAttribute("data-state", s), state);
        const label = "1516 " + state + " " + theme;
        expect(await measureContrast(page, label, ".card__header [data-echip]"), label).toEqual([]);
        expect(await measureEdges(page, label, ".card__header [data-echip]"), label).toEqual([]);
      }
    });
  }
});
