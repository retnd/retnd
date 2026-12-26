import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const SUPERSEDED = "mk-2026-09-03-a";
const HOSTS = ".tooltip, .fieldhelp";
const popups = (page: Page) => page.locator(".tooltip__pop:visible, .fieldhelp__pop:visible");

interface Case {
  name: string;
  dialog: string;
  prepare(page: Page): Promise<Locator>;
  arrange?(dlg: Locator, page: Page): Promise<void>;
}

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator("[data-encryption-card]");
  await expect(c).toBeVisible();
  await expect(c.getByRole("switch")).toBeVisible();
  return c;
}

const EXTERNAL_FILE = async (dlg: Locator, page: Page) => {
  await dlg.getByRole("radio", { name: "File", exact: true }).focus();
  await page.keyboard.press("Space");
  await expect(dlg.getByRole("textbox", { name: "Path to the key file" })).toBeVisible();
};

const cases: Case[] = [
  {
    name: "Use an external key reference",
    dialog: "Use an external key reference",
    prepare: async (page) => (await card(page, "encryption-on")).getByRole("button", { name: "Use an external key reference instead" }),
    arrange: EXTERNAL_FILE
  },
  {
    name: "Re-encrypt the copies under a key",
    dialog: "Re-encrypt the copies under " + SUPERSEDED,
    prepare: async (page) => {
      const c = await card(page, "encryption-external-rotation");
      const row = c.locator('tr[data-key-id="' + SUPERSEDED + '"]');
      await expect(row).toBeVisible();
      return row.getByRole("button", { name: "Re-encrypt…" });
    }
  }
];

async function openWithKeyboard(page: Page, opener: Locator, c: Case): Promise<Locator> {
  await opener.focus();
  await page.keyboard.press("Enter");
  const dlg = page.getByRole("dialog", { name: c.dialog });
  await expect(dlg).toBeVisible();
  if (c.arrange) await c.arrange(dlg, page);
  return dlg;
}

async function hostCenters(page: Page, opener: Locator, c: Case): Promise<{ x: number; y: number }[]> {
  const dlg = await openWithKeyboard(page, opener, c);
  await page.waitForTimeout(300);
  const centers: { x: number; y: number }[] = [];
  for (const host of await dlg.locator(HOSTS).all()) {
    const box = await host.boundingBox();
    if (box !== null && box.width > 0 && box.height > 0) centers.push({ x: box.x + box.width / 2, y: box.y + box.height / 2 });
  }
  await page.keyboard.press("Escape");
  await expect(dlg).toBeHidden();
  await expect(opener).toBeFocused();
  return centers;
}

for (const c of cases) {
  test.describe("#1765 #1672 " + c.name, () => {
    test("one Escape closes the dialog when it opened under a resting pointer, wherever its help is", async ({ page }) => {
      const opener = await c.prepare(page);
      const centers = await hostCenters(page, opener, c);
      expect(centers.length, "the dialog has no help to rest the pointer on").toBeGreaterThan(0);
      for (const at of centers) {
        await page.mouse.move(at.x, at.y);
        const dlg = await openWithKeyboard(page, opener, c);
        await page.waitForTimeout(500);
        await expect(popups(page), "a pop-up opened by itself at " + at.x + "," + at.y).toHaveCount(0);
        await page.keyboard.press("Escape");
        await expect(dlg, "the first Escape went to a pop-up").toBeHidden();
        await expect(opener).toBeFocused();
      }
    });

    test("a pointer that moves onto the help opens it, and Escape then closes only the pop-up", async ({ page }) => {
      const opener = await c.prepare(page);
      const centers = await hostCenters(page, opener, c);
      const at = centers[0];
      await page.mouse.move(at.x, at.y);
      const dlg = await openWithKeyboard(page, opener, c);
      await page.waitForTimeout(300);
      await page.mouse.move(at.x + 5, at.y + 2);
      await expect(popups(page)).toHaveCount(1);
      await page.keyboard.press("Escape");
      await expect(popups(page)).toHaveCount(0);
      await expect(dlg).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(dlg).toBeHidden();
    });
  });
}

test.describe("#1672 the pop-up under a resting pointer does not sit over the dialog's own button", () => {
  const c = cases[0];

  test("Save reference can be clicked when the dialog opened under a resting pointer", async ({ page }) => {
    const opener = await c.prepare(page);
    const centers = await hostCenters(page, opener, c);
    for (const at of centers) {
      await page.mouse.move(at.x, at.y);
      const dlg = await openWithKeyboard(page, opener, c);
      await page.waitForTimeout(500);
      await dlg.getByRole("textbox", { name: "Path to the key file" }).focus();
      await page.keyboard.type("/etc/retnd/keys/age-2027.txt");
      await page.waitForTimeout(300);
      await dlg.getByRole("button", { name: "Save reference" }).click({ timeout: 4000 });
      await expect(dlg).toBeHidden();
      await page.reload();
      await c.prepare(page);
    }
  });

  test("typing in a field after a click does not leave its help over Save", async ({ page }) => {
    const opener = await c.prepare(page);
    await opener.click();
    const dlg = page.getByRole("dialog", { name: c.dialog });
    await expect(dlg).toBeVisible();
    await dlg.getByRole("radio", { name: "File", exact: true }).check();
    const path = dlg.getByRole("textbox", { name: "Path to the key file" });
    await path.click();
    await path.fill("/etc/retnd/keys/age-2027.txt");
    await page.mouse.move(1, 1);
    await page.waitForTimeout(300);
    await expect(popups(page)).toHaveCount(0);
    await dlg.getByRole("button", { name: "Save reference" }).click({ timeout: 4000 });
    await expect(dlg).toBeHidden();
  });
});
