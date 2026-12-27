import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { chooseLocalDirectory, engineChoice, rail } from "./1703-wizard-steps";
import { measureBorders, measureContrast, open, preselectTheme, setTheme } from "./helpers";

const SET = "/sets/production/postgres-primary";
const LABEL = "Most files and directories in one run";

async function editCard(page: Page) {
  await open(page, SET);
  await page.getByRole("button", { name: "Edit incremental settings" }).click();
  await expect(page.getByLabel(LABEL)).toBeVisible();
}

async function toVerification(page: Page) {
  await open(page, "/sets/new");
  await chooseLocalDirectory(page);
  await rail(page, "Engine").click();
  await engineChoice(page, "kopia").check();
  await rail(page, "Repository").click();
  await page.getByRole("radio", { name: /primary-nas/ }).check();
  await rail(page, "Verification").click();
  await expect(page.getByLabel(LABEL)).toBeVisible();
}

test("#1871 a set's page sets an entry ceiling, shows it and takes it away", async ({ page }) => {
  await editCard(page);
  await page.getByLabel(LABEL).fill("500000");
  await page.getByRole("button", { name: "Save incremental settings" }).click();
  await expect(page.getByTestId("max-entries-row")).toContainText("500,000");
  await page.getByRole("button", { name: "Edit incremental settings" }).click();
  await page.getByLabel(LABEL).fill("");
  await page.getByRole("button", { name: "Save incremental settings" }).click();
  await expect(page.getByTestId("max-entries-row")).toContainText("No ceiling");
});

test("#1871 a set's page refuses text that is not a number instead of taking the ceiling away", async ({ page }) => {
  await editCard(page);
  await page.getByLabel(LABEL).fill("500000");
  await page.getByRole("button", { name: "Save incremental settings" }).click();
  await expect(page.getByTestId("max-entries-row")).toContainText("500,000");
  await page.getByRole("button", { name: "Edit incremental settings" }).click();
  const save = page.getByRole("button", { name: "Save incremental settings" });
  for (const typed of ["5e", "-"]) {
    await page.getByLabel(LABEL).fill("");
    await page.getByLabel(LABEL).pressSequentially(typed);
    await expect(save, typed).toBeDisabled();
    await expect(page.getByTestId("max-entries-field")).toContainText("Enter a whole number");
  }
  await page.getByLabel(LABEL).press("ControlOrMeta+a");
  await page.getByLabel(LABEL).press("Delete");
  await save.click();
  await expect(page.getByTestId("max-entries-row")).toContainText("No ceiling");
});

for (const [label, refusal] of [
  ["Sampled share of files (%)", "Enter a whole percentage between 1 and 100."],
  ["Read every file every (days)", "Enter a number of days"],
  ["Restore drill every (days)", "Enter a number of days"]
] as const) {
  test("#1871 a set's page refuses text that is not a number in " + label, async ({ page }) => {
    await editCard(page);
    await page.getByLabel(LABEL).fill("500000");
    await page.getByLabel(label).fill("");
    await page.getByLabel(label).pressSequentially("5e");
    await expect(page.getByText(refusal)).toBeVisible();
    await expect(page.getByRole("button", { name: "Save incremental settings" })).toBeDisabled();
  });
}

test("#1871 the wizard takes the ceiling into its review and refuses a value that is not a count", async ({ page }) => {
  await toVerification(page);
  await page.getByLabel(LABEL).fill("many");
  await expect(rail(page, "Verification")).toHaveAttribute("data-complete", "false");
  await page.getByLabel(LABEL).fill("500000");
  await expect(rail(page, "Verification")).toHaveAttribute("data-complete", "true");
  await rail(page, "Review").click();
  await expect(page.getByText("at most 500,000 files and directories")).toBeVisible();
});

for (const theme of ["light", "dark"] as const) {
  test("#1871 the entry ceiling field meets WCAG AA in " + theme, async ({ page }) => {
    await preselectTheme(page, theme);
    await editCard(page);
    await setTheme(page, theme);
    await page.getByLabel(LABEL).fill("-1");
    const failures = await measureContrast(page, "set page " + theme, '[data-testid="max-entries-field"]');
    await page.getByLabel(LABEL).fill("500000");
    failures.push(...(await measureBorders(page, "set page field " + theme, '[data-testid="max-entries-field"] input')));
    await toVerification(page);
    await setTheme(page, theme);
    failures.push(...(await measureContrast(page, "wizard " + theme, '[data-testid="max-entries-field"]')));
    failures.push(...(await measureBorders(page, "wizard field " + theme, '[data-testid="max-entries-field"] input')));
    expect(failures).toEqual([]);
  });
}
