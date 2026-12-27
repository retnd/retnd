import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, open, setTheme, spaGo } from "./helpers";

const REPLACING = "Replacing the drive, spread over its life";

async function ownDrive(page: Page) {
  await spaGo(page, "/storage-costs");
  const table = page.getByTestId("cost-table-all");
  await expect(table).toBeVisible();
  const heads = await table.getByRole("columnheader").allTextContents();
  const column = heads.findIndex((h) => h.includes("Samsung 990 PRO")) - 1;
  expect(column, heads.join(" | ")).toBeGreaterThanOrEqual(0);
  return (row: RegExp) => table.getByRole("row", { name: row }).getByRole("cell").nth(column);
}

async function save(page: Page, button: string) {
  await page.getByRole("button", { name: button }).click();
  await expect(page.getByRole("status").filter({ hasText: "Saved." })).toBeVisible();
}

test.describe("#1889 my own drives cost what replacing them costs, plus power", () => {
  test("the Drives card takes a replacement price beside the price paid, and the costs page follows it (#1889)", async ({ page }) => {
    await open(page, "/settings");
    const replacement = page.getByLabel("Device 1 replacement price");
    await expect(replacement).toHaveValue("120");
    await expect(page.getByLabel("Device 1 price paid")).toHaveValue("100");
    await expect(page.getByTestId("drive-price-help")).toContainText("what a new drive like it costs today");

    await spaGo(page, "/storage-costs");
    let cell = await ownDrive(page);
    const written = (await cell(/^per GB written/i).textContent()) ?? "";
    await spaGo(page, "/settings");
    await replacement.fill("240");
    await save(page, "Save drives");
    cell = await ownDrive(page);
    const doubled = (await cell(/^per GB written/i).textContent()) ?? "";
    expect(parseFloat(doubled) / parseFloat(written), written + " then " + doubled).toBeCloseTo(2, 1);
    await expect(cell(/^notes/i)).not.toContainText("price paid");
  });

  test("the month opens into both parts and they add up to it (#1889)", async ({ page }) => {
    await open(page, "/storage-costs");
    const cell = await ownDrive(page);
    const month = cell(/^per month for everything/i);
    await month.getByText("What is in it").click();
    const parts = await month.getByRole("listitem").allTextContents();
    expect(parts).toHaveLength(2);
    expect(parts[0]).toContain(REPLACING);
    expect(parts[1]).toMatch(/^Power: /);
    const amount = (s: string) => Number(/([\d.]+) USD/.exec(s)?.[1]);
    const total = amount((await month.locator("b").textContent()) ?? "");
    expect(Math.abs(amount(parts[0]) + amount(parts[1]) - total), parts.join(" | ") + " against " + total).toBeLessThanOrEqual(0.011);
  });

  test("without a replacement price the column says the price paid is used (#1889)", async ({ page }) => {
    await open(page, "/settings");
    await page.getByLabel("Device 1 replacement price").fill("");
    await save(page, "Save drives");
    const cell = await ownDrive(page);
    await expect(cell(/^notes/i)).toContainText("the replacement price is not entered, so the price paid is used");
  });

  test("without a price for power the month is at least the rest, and says what is missing (#1889)", async ({ page }) => {
    await open(page, "/settings");
    await page.getByLabel("Power price per kWh").fill("");
    await save(page, "Save prices");
    const cell = await ownDrive(page);
    const month = cell(/^per month for everything/i);
    await expect(month.locator("b")).toContainText(/^at least [\d.]+ USD/);
    await expect(month.locator("b")).toContainText("storage_costs.power_price_per_kwh");
    await expect(cell(/^stored, per GB and month/i)).toContainText("storage_costs.power_price_per_kwh");
  });

  test("the new texts fit 360px (#1889)", async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 });
    for (const [path, id] of [["/settings", "drive-price-help"], ["/storage-costs", "cost-own-drives"]]) {
      await open(page, path);
      await expect(page.getByTestId(id)).toBeVisible();
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow, path + " sideways scroll in px").toBeLessThanOrEqual(0);
    }
  });

  for (const theme of ["light", "dark"] as const) {
    test(`the new texts meet WCAG AA in the ${theme} theme (#1889)`, async ({ page }) => {
      await open(page, "/settings");
      await expect(page.getByTestId("drive-price-help")).toBeVisible();
      await setTheme(page, theme);
      expect(await measureContrast(page, `#1889 drives card, ${theme}`, '[data-testid="drive-settings"]')).toEqual([]);
      await page.getByLabel("Device 1 replacement price").fill("");
      await save(page, "Save drives");
      const cell = await ownDrive(page);
      await cell(/^per month for everything/i).getByText("What is in it").click();
      await expect(page.getByTestId("cost-own-drives")).toBeVisible();
      expect(await measureContrast(page, `#1889 how drives are priced, ${theme}`, '[data-testid="cost-own-drives"]')).toEqual([]);
      expect(await measureContrast(page, `#1889 costs table, ${theme}`, '[data-testid="cost-table-all"]')).toEqual([]);
    });
  }
});
