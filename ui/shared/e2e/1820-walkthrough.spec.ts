import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const SIZE = { width: 1280, height: 800 };
test.use({ viewport: SIZE, video: process.env.E2E_VIDEO ? { mode: "on", size: SIZE } : "off" });

test("1820 walkthrough: jump from the tree, scroll, drag the border, use the keyboard (#1820)", async ({ page }) => {
  await open(page, "/settings", "assurance-default-untested", { wire: true });
  const tree = page.getByRole("tree", { name: "Settings panels" });
  await expect(tree).toBeVisible();
  await page.waitForTimeout(800);
  await tree.getByRole("treeitem", { name: "Platform" }).click();
  await expect(page.locator("#platform")).toBeFocused();
  await page.waitForTimeout(900);
  await page.mouse.move(700, 400);
  await page.mouse.wheel(0, -1500);
  await page.waitForTimeout(900);
  const handle = page.getByRole("separator", { name: "Resize side panel" });
  const box = (await handle.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + 300);
  await page.mouse.down();
  await page.mouse.move(box.x + 140, box.y + 300, { steps: 12 });
  await page.mouse.up();
  await page.waitForTimeout(700);
  await tree.getByRole("treeitem").first().focus();
  for (let i = 0; i < 4; i++) await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(1200);
  await expect(page).toHaveURL(/#/);
});
