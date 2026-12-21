import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const popups = (page: import("@playwright/test").Page) => page.locator(".tooltip__pop:visible");

test.describe("#1765 giving focus back does not open the opener's tooltip", () => {
  for (const how of ["Cancel", "Escape"] as const) {
    test("Rotate key, closed with " + how, async ({ page }) => {
      await open(page, "/settings", "encryption-on");
      const card = page.locator("[data-encryption-card]");
      const opener = card.getByRole("button", { name: "Rotate key" });
      await expect(opener).toBeVisible();
      await opener.focus();
      await page.keyboard.press("Enter");
      const dlg = page.getByRole("dialog", { name: "Rotate the managed key?" });
      await expect(dlg).toBeVisible();
      await expect(popups(page)).toHaveCount(0);
      await page.mouse.move(1, 1);
      if (how === "Escape") await page.keyboard.press("Escape");
      else await dlg.locator(".card__footer").getByRole("button").first().click();
      await expect(dlg).toBeHidden();
      await expect(opener).toBeFocused();
      await page.waitForTimeout(400);
      await expect(popups(page)).toHaveCount(0);
    });
  }

  test("control: Tab onto the same button still opens its tooltip", async ({ page }) => {
    await open(page, "/settings", "encryption-on");
    const opener = page.locator("[data-encryption-card]").getByRole("button", { name: "Rotate key" });
    await expect(opener).toBeVisible();
    await page.mouse.move(1, 1);
    await opener.focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    await expect(opener).toBeFocused();
    await expect(popups(page)).toHaveCount(1);
  });
});
