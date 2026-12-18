import { expect, test } from "@playwright/test";
import { LOCAL, LOCAL_READ_ONLY, OLD, TWIN, applyWith } from "./1704-twin-steps";

test.describe("#1704 both sets side by side", () => {
  test("after the create the two sets' last runs are in one card, side by side", async ({ page }) => {
    await applyWith(page, LOCAL_READ_ONLY);
    const compare = page.getByTestId("twin-compare");
    await expect(compare).toBeVisible();
    const old = compare.getByTestId("twin-compare-old");
    const twin = compare.getByTestId("twin-compare-new");
    await expect(old).toContainText(OLD);
    await expect(twin).toContainText(TWIN);
    const a = await old.boundingBox();
    const b = await twin.boundingBox();
    expect(a && b && Math.abs(a.y - b.y) < 4 && a.x + a.width <= b.x + 1).toBeTruthy();
  });

  test("each column says its engine, its last run and its state", async ({ page }) => {
    await applyWith(page, LOCAL);
    const old = page.getByTestId("twin-compare-old");
    const twin = page.getByTestId("twin-compare-new");
    await expect(old).toContainText("Artifact");
    await expect(twin).toContainText("Incremental");
    await expect(old.getByTestId("compare-last-run")).not.toHaveText("No run yet");
    await expect(twin.getByTestId("compare-last-run")).toHaveText("No run yet");
    await expect(old.getByTestId("compare-state")).toBeVisible();
    await expect(twin.getByTestId("compare-state")).toBeVisible();
  });

  test("says run both until you believe it, and that retiring the old set is the existing disable and remove", async ({ page }) => {
    await applyWith(page, LOCAL);
    const compare = page.getByTestId("twin-compare");
    await expect(compare).toContainText("run both");
    await expect(compare).toContainText("disable");
    await expect(compare).toContainText("remove");
  });

  test("Read both again re-reads the two sets", async ({ page }) => {
    await applyWith(page, LOCAL);
    await page.getByRole("button", { name: "Read both again" }).click();
    await expect(page.getByTestId("twin-compare-new").getByTestId("compare-last-run")).toBeVisible();
  });
});
