import { expect, test } from "@playwright/test";
import { open } from "./helpers";
import { chooseLocalDirectory, engineChoice, proveSshSource, rail } from "./1703-wizard-steps";

test.describe("#1707 the first-run wizard's Engine step before any configuration exists", () => {
  test("a directory on this machine is suggested Incremental, with the engine's own sentence", async ({ page }) => {
    await open(page, "/sets/new", "first-run");
    await chooseLocalDirectory(page);
    await rail(page, "Engine").click();
    await expect(page.getByTestId("engine-reason")).toHaveText(/can be walked in bounded memory/);
    await expect(page.getByTestId("engine-suggested")).toHaveText("Suggested for this source");
    await expect(engineChoice(page, "kopia")).toBeChecked();
    await expect(page.getByText(/has not been configured yet/i)).toHaveCount(0);
  });

  test("an SSH source is suggested Artifact, and nothing on the step says the instance is unconfigured", async ({ page }) => {
    await open(page, "/sets/new", "first-run");
    await proveSshSource(page);
    await rail(page, "Engine").click();
    await expect(page.getByTestId("engine-reason")).toHaveText(/cannot be walked in bounded memory/);
    await expect(engineChoice(page, "artifact")).toBeChecked();
    await expect(page.getByRole("alert")).toHaveCount(0);
    await expect(page.getByText(/has not been configured yet/i)).toHaveCount(0);
  });
});
