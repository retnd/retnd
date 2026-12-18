import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

const WEEK34 = "media-week34.tar";
const WEEK34_ID = "media/weekly-archive/" + WEEK34;
const PAGE = "/backups/media/weekly-archive/" + WEEK34;
const ASIDE = "/data/backups/media/2026/w34/.aside/";
const dialog = (page: Page) => page.getByRole("dialog");
const recovery = (page: Page) => page.getByTestId("recovery-card");
const moveAside = (page: Page) => recovery(page).getByRole("button", { name: "Move the copy aside and retry…" });
const acknowledgement = (page: Page) => dialog(page).getByRole("checkbox", { name: /retention will not track it/ });
const confirm = (page: Page) => dialog(page).getByRole("button", { name: "Move aside and retry" });
const hold = async (page: Page) => {
  if (process.env.E2E_VIDEO) await page.waitForTimeout(1500);
};

async function refused(page: Page, scenario = "own-copy-mismatch") {
  await open(page, PAGE, scenario);
  await page.getByRole("button", { name: "Retry ingestion" }).click();
  await expect(recovery(page).getByRole("status")).toContainText("does not match");
}

async function openDialog(page: Page) {
  await moveAside(page).click();
  await page.mouse.move(2, 2);
  await expect(dialog(page)).toBeVisible();
}

test.describe("#1639 a refused retry can move the mismatching copy aside when the operator says so", () => {
  test("#1639 the refused retry shows the engine's sentence and offers the move as a 44px action", async ({ page }) => {
    await refused(page);
    await expect(recovery(page).getByRole("status")).toContainText("--move-copy-aside");
    await expect(moveAside(page)).toBeVisible();
    expect((await moveAside(page).boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await hold(page);
  });

  test("#1639 the action is not offered before a retry is refused, nor for a copy that is the only one", async ({ page }) => {
    await open(page, PAGE, "own-copy-mismatch");
    await expect(moveAside(page)).toHaveCount(0);
    await open(page, PAGE, "own-copy-unverified");
    await page.getByRole("button", { name: "Retry ingestion" }).click();
    await expect(recovery(page).getByRole("status")).toContainText("could not be verified");
    await expect(moveAside(page)).toHaveCount(0);
  });

  test("#1639 the dialog says where the file goes and that retention will not track it, and waits for the acknowledgement", async ({ page }) => {
    await refused(page);
    await openDialog(page);
    await expect(dialog(page)).toContainText(ASIDE);
    await expect(dialog(page)).toContainText("retention and the capacity guard do not track");
    await expect(dialog(page)).toContainText("Nothing removes it on its own");
    await expect(dialog(page)).not.toContainText("fetches a fresh copy");
    await expect(dialog(page)).toContainText("size recorded when it was discovered");
    await expect(dialog(page)).toContainText("retnd retry " + WEEK34_ID + " --move-copy-aside");
    await expect(confirm(page)).toBeDisabled();
    await acknowledgement(page).check();
    await expect(confirm(page)).toBeEnabled();
    await hold(page);
  });

  for (const theme of ["light", "dark"] as const) {
    test("#1639 confirming moves the copy aside, retries, and says where the copy went, in the " + theme + " theme", async ({ page }) => {
      await refused(page);
      await setTheme(page, theme);
      await hold(page);
      await openDialog(page);
      await hold(page);
      await acknowledgement(page).check();
      await hold(page);
      await confirm(page).click();
      await expect(dialog(page).getByRole("heading", { name: "Moved aside and retried" })).toBeVisible();
      await expect(dialog(page).getByTestId("move-aside-result")).toContainText(ASIDE);
      await hold(page);
      await dialog(page).getByRole("button", { name: "Close" }).click();
      await expect(dialog(page)).toHaveCount(0);
      await expect(recovery(page)).toHaveCount(0);
      await hold(page);
    });
  }

  test("#1639 Cancel and Escape close the dialog and move nothing", async ({ page }) => {
    await refused(page);
    await openDialog(page);
    await expect(dialog(page).getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog(page)).toHaveCount(0);
    await expect(moveAside(page)).toBeFocused();
    await openDialog(page);
    await dialog(page).getByRole("button", { name: "Cancel" }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(recovery(page)).toBeVisible();
  });

  test("#1639 Tab and Shift+Tab stay inside the dialog, and every control is a 44px target", async ({ page }) => {
    await refused(page);
    await openDialog(page);
    await acknowledgement(page).check();
    for (let i = 0; i < 10; i++) {
      await page.keyboard.press("Tab");
      expect(await dialog(page).evaluate((d) => d.contains(document.activeElement))).toBe(true);
    }
    for (let i = 0; i < 10; i++) {
      await page.keyboard.press("Shift+Tab");
      expect(await dialog(page).evaluate((d) => d.contains(document.activeElement))).toBe(true);
    }
    const label = dialog(page).locator("label").filter({ hasText: /retention will not track it/ });
    expect((await label.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    for (const name of ["Cancel", "Move aside and retry"]) {
      expect((await dialog(page).getByRole("button", { name }).boundingBox())!.height).toBeGreaterThanOrEqual(44);
    }
  });

  test("#1639 on a short screen the dialog's column scrolls and its buttons stay on screen", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 520 });
    await refused(page);
    await openDialog(page);
    const box = (await dialog(page).boundingBox())!;
    expect(box.height).toBeLessThanOrEqual(520);
    await expect(confirm(page)).toBeInViewport();
    await expect(dialog(page).getByRole("button", { name: "Cancel" })).toBeInViewport();
    const scrolls = await dialog(page).getByTestId("move-aside-body").evaluate((el) => {
      const cs = getComputedStyle(el);
      return cs.overflowY === "auto" || cs.overflowY === "scroll";
    });
    expect(scrolls, "the dialog's body is the part that scrolls").toBe(true);
  });

  for (const theme of ["light", "dark"] as const) {
    test("#1639 a move the engine refuses keeps the dialog open with the engine's sentence, in the " + theme + " theme", async ({ page }) => {
      await refused(page, "own-copy-mismatch-move-fails");
      await setTheme(page, theme);
      await openDialog(page);
      await acknowledgement(page).check();
      await confirm(page).click();
      await expect(dialog(page).getByRole("alert")).toContainText("could not be moved");
      await expect(confirm(page)).toBeEnabled();
      expect(await measureContrast(page, "1639 move refused " + theme, "[role=dialog] [role=alert]"), "pairs under AA").toEqual([]);
      await hold(page);
    });
  }

  for (const theme of ["light", "dark"] as const) {
    test("#1639 the action and the dialog meet WCAG AA in the " + theme + " theme", async ({ page }) => {
      await refused(page);
      await setTheme(page, theme);
      expect(await measureContrast(page, "1639 recovery card " + theme, "[data-testid=recovery-card]"), "pairs under AA").toEqual([]);
      await openDialog(page);
      expect(await measureContrast(page, "1639 dialog " + theme, "[role=dialog]"), "pairs under AA").toEqual([]);
      await acknowledgement(page).check();
      expect(await measureContrast(page, "1639 dialog acknowledged " + theme, "[role=dialog]"), "pairs under AA").toEqual([]);
      await confirm(page).click();
      await expect(dialog(page).getByTestId("move-aside-result")).toContainText(ASIDE);
      expect(await measureContrast(page, "1639 dialog result " + theme, "[role=dialog]"), "pairs under AA").toEqual([]);
    });
  }
});
