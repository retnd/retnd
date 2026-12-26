import { expect, test } from "@playwright/test";
import { open } from "./helpers";
import { chooseLocalDirectory, rail } from "./1703-wizard-steps";

const SIZE = { width: 1100, height: 1000 };
test.use({ viewport: SIZE, video: process.env.E2E_VIDEO ? { mode: "on", size: SIZE } : "off" });

test("1707 walkthrough: the Engine step on a first run (#1707)", async ({ page }) => {
  await open(page, "/sets/new", "first-run");
  await page.waitForTimeout(700);
  await chooseLocalDirectory(page);
  await page.waitForTimeout(900);
  await rail(page, "Engine").click();
  await expect(page.getByRole("radio", { name: /Incremental/ })).toBeVisible();
  await page.waitForTimeout(1200);
  await page.mouse.move(600, 500);
  await page.mouse.wheel(0, 360);
  await page.waitForTimeout(3000);
});
