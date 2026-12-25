import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

const SET = "/sets/production/postgres-primary";
const dialogOf = (page: Page) => page.getByRole("dialog", { name: "Retention preview" });

async function preview(page: Page, scenario: string) {
  await open(page, SET, scenario);
  await page.getByRole("button", { name: "Preview retention plan" }).click();
  await expect(dialogOf(page)).toBeVisible();
  await expect(dialogOf(page).getByText(/Plan retplan/)).toBeVisible();
}

async function apply(page: Page) {
  await dialogOf(page).getByRole("button", { name: /^Continue/ }).click();
  await page.getByRole("button", { name: /^Delete \d+ backups$/ }).click();
}

test.describe("#1831 retention apply runs in the background", () => {
  test("while the restore point is read, the dialog stays open and says what is read (#1831)", async ({ page }) => {
    await preview(page, "prune-reading");
    await apply(page);
    const status = dialogOf(page).getByRole("status");
    await expect(status).toContainText("is read in full");
    await expect(status).toContainText("Nothing is deleted until that read is done");
    await page.waitForTimeout(800);
    await expect(dialogOf(page)).toBeVisible();
  });

  test("the dialog closes by itself when the operation is done (#1831)", async ({ page }) => {
    await preview(page, "prune-reading");
    await apply(page);
    await expect(dialogOf(page).getByRole("status")).toBeVisible();
    await expect(dialogOf(page)).toBeHidden({ timeout: 12_000 });
  });

  test("closing it during the read and coming back shows a fresh preview, not a stuck read (#1831)", async ({ page }) => {
    await preview(page, "prune-reading");
    await apply(page);
    await expect(dialogOf(page).getByRole("status")).toBeVisible();
    await page.waitForTimeout(600);
    await page.mouse.click(4, 4);
    await expect(dialogOf(page)).toBeHidden();
    await page.waitForTimeout(600);
    await page.getByRole("button", { name: "Preview retention plan" }).click();
    await expect(dialogOf(page)).toBeVisible();
    await expect(dialogOf(page).getByText(/Plan retplan/)).toBeVisible();
    await expect(dialogOf(page).getByRole("status")).toHaveCount(0);
  });

  test("a plan that went stale during the read says nothing was deleted and why (#1831)", async ({ page }) => {
    await preview(page, "prune-reading-stale");
    await apply(page);
    await expect(dialogOf(page).getByText("Plan rejected", { exact: true })).toBeVisible({ timeout: 12_000 });
    await expect(dialogOf(page)).toContainText("nothing was deleted");
    await expect(dialogOf(page)).toContainText("the backup set changed while the restore point was being read");
    await expect(dialogOf(page).getByRole("button", { name: "Review new plan" })).toBeVisible();
    await page.waitForTimeout(600);
  });

  test("a plan held because the restore point is only on a medium says so and cannot be applied (#1831)", async ({ page }) => {
    await preview(page, "prune-held");
    await expect(dialogOf(page)).toContainText("Nothing in this backup set can be deleted yet");
    await expect(dialogOf(page)).toContainText("only on storage medium offsite_s3");
    await expect(dialogOf(page).getByRole("button", { name: /^Continue/ })).toBeDisabled();
    await page.waitForTimeout(600);
  });

  test("a copy that was set aside is named, with why the plan was made again (#1831)", async ({ page }) => {
    await preview(page, "prune-set-aside");
    await expect(dialogOf(page)).toContainText("backup-20260829.dump.zst");
    await expect(dialogOf(page)).toContainText("quarantined");
    await expect(dialogOf(page)).toContainText("made again without it");
    await page.waitForTimeout(600);
  });

  test("the restore point sentence starts with a capital and ends with a full stop (#1831)", async ({ page }) => {
    await preview(page, "default");
    await expect(dialogOf(page)).toContainText(/Before the first delete, .* nothing in this backup set is deleted\./);
  });
});

const states = ["prune-reading", "prune-reading-stale", "prune-held", "prune-set-aside"] as const;
for (const w of [1280, 360]) for (const theme of ["light", "dark"] as const) for (const scenario of states) {
  test(`#1831 the dialog at ${w}px, ${theme}, ${scenario}: no sideways scroll, nothing cut, contrast measured`, async ({ page }) => {
    await page.setViewportSize({ width: w, height: 900 });
    await preview(page, scenario);
    await setTheme(page, theme);
    if (scenario === "prune-reading" || scenario === "prune-reading-stale") {
      await apply(page);
      if (scenario === "prune-reading") await expect(dialogOf(page).getByRole("status")).toBeVisible();
      else await expect(dialogOf(page).getByText("Plan rejected", { exact: true })).toBeVisible({ timeout: 12_000 });
    }
    const box = await dialogOf(page).boundingBox();
    expect(box!.x, "dialog left edge").toBeGreaterThanOrEqual(0);
    expect(box!.x + box!.width, "dialog right edge").toBeLessThanOrEqual(w);
    const cut = await dialogOf(page).evaluate((d) => {
      const out: string[] = [];
      d.querySelectorAll("p, span, h2, button, li").forEach((e) => {
        if (e.scrollWidth > e.clientWidth + 1 && getComputedStyle(e).overflowX === "visible" && e.clientWidth > 0 && (e.textContent ?? "").trim() && e.children.length === 0) {
          const r = e.getBoundingClientRect(), dr = d.getBoundingClientRect();
          if (r.right > dr.right + 1) out.push((e.textContent ?? "").slice(0, 40));
        }
      });
      return out;
    });
    expect(cut, "text running out of the dialog").toEqual([]);
    expect(await measureContrast(page, `#1831 dialog ${scenario} ${w} ${theme}`, '[role="dialog"]')).toEqual([]);
  });
}
