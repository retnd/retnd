import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const beat = (ms: number, p: Page) => (process.env.E2E_VIDEO ? p.waitForTimeout(ms) : Promise.resolve());

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 800, height: 563 } } : "off" });

async function showPointer(page: Page) {
  await page.addInitScript(() => {
    const dot = document.createElement("div");
    dot.style.cssText = "position:fixed;z-index:2147483647;width:14px;height:14px;margin:-7px 0 0 -7px;border-radius:50%;background:#e5484d;border:2px solid #fff;pointer-events:none;left:-20px;top:-20px";
    addEventListener("DOMContentLoaded", () => document.documentElement.appendChild(dot));
    const key = document.createElement("div");
    key.style.cssText = "position:fixed;z-index:2147483647;left:16px;top:16px;padding:6px 12px;border-radius:6px;background:#111;color:#fff;font:600 16px monospace;display:none";
    addEventListener("DOMContentLoaded", () => document.documentElement.appendChild(key));
    addEventListener("keydown", (e) => {
      key.textContent = "key: " + e.key;
      key.style.display = "block";
      setTimeout(() => { key.style.display = "none"; }, 1400);
    }, true);
    addEventListener("mousemove", (e) => {
      dot.style.left = e.clientX + "px";
      dot.style.top = e.clientY + "px";
    }, true);
  });
}

async function openExternalReference(page: Page) {
  const opener = page.locator("[data-encryption-card]").getByRole("button", { name: "Use an external key reference instead" });
  await expect(opener).toBeVisible();
  await opener.focus();
  await page.keyboard.press("Enter");
  const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
  await expect(dlg).toBeVisible();
  await dlg.getByRole("radio", { name: "File", exact: true }).focus();
  await page.keyboard.press("Space");
  const path = dlg.getByRole("textbox", { name: "Path to the key file" });
  await expect(path).toBeVisible();
  return { opener, dlg, path };
}

for (const theme of ["light"] as const) {
  test("#1672 walkthrough: a dialog that opens under the resting pointer closes on the first Escape", async ({ page }) => {
    test.setTimeout(120_000);
    await showPointer(page);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-on");
    await setTheme(page, theme);
    const first = await openExternalReference(page);
    const box = await first.path.boundingBox();
    if (box === null) throw new Error("no path field");
    for (let i = 0; i < 3 && (await first.dlg.isVisible()); i++) await page.keyboard.press("Escape");
    await expect(first.dlg).toBeHidden();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await beat(1200, page);
    const { dlg } = await openExternalReference(page);
    await beat(2800, page);
    await page.keyboard.press("Escape");
    await beat(2500, page);
    const stillOpen = await dlg.isVisible();
    await page.keyboard.press("Escape");
    await expect(dlg).toBeHidden();
    await beat(1500, page);
    expect(stillOpen, "the first Escape went to a help pop-up and the dialog stayed").toBe(false);
  });

  test("#1672 walkthrough: Save reference is not covered by a help pop-up the pointer did not ask for", async ({ page }) => {
    test.setTimeout(120_000);
    await showPointer(page);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-on");
    await setTheme(page, theme);
    const first = await openExternalReference(page);
    const box = await first.path.boundingBox();
    if (box === null) throw new Error("no path field");
    for (let i = 0; i < 3 && (await first.dlg.isVisible()); i++) await page.keyboard.press("Escape");
    await expect(first.dlg).toBeHidden();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await beat(1200, page);
    const { dlg, path } = await openExternalReference(page);
    await path.focus();
    await page.keyboard.type("/etc/retnd/keys/age-2027.txt", { delay: process.env.E2E_VIDEO ? 60 : 0 });
    await beat(1500, page);
    const saved = await dlg.getByRole("button", { name: "Save reference" }).click({ timeout: 4000 }).then(() => true, () => false);
    await beat(1500, page);
    if (!saved) await page.keyboard.press("Escape");
    await expect(dlg).toBeHidden();
    expect(saved, "a help pop-up sat over Save reference").toBe(true);
  });
}
