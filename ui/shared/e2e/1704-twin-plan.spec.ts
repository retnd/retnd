import { expect, test } from "@playwright/test";
import { open } from "./helpers";
import { DOMAIN, LOCAL, LOCAL_READ_ONLY, OLD, openTwinFromTheSet, planWith, showPlan } from "./1704-twin-steps";

test.describe("#1704 the twin action is on the artifact set's page", () => {
  test("an artifact set offers Twin as incremental and it opens the twin page", async ({ page }) => {
    await openTwinFromTheSet(page, LOCAL);
    await expect(page.getByRole("heading", { name: "Twin as incremental" })).toBeVisible();
    await expect(page.getByText("never converted", { exact: false })).toBeVisible();
  });

  test("an incremental set does not offer it", async ({ page }) => {
    await open(page, "/sets/production/postgres-primary");
    await expect(page.getByRole("heading", { name: "Production PostgreSQL" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Twin as incremental" })).toHaveCount(0);
  });

  test("with the engine off the page says so and offers no plan", async ({ page }) => {
    await open(page, "/sets/" + OLD + "/twin", "engine-off");
    await expect(page.getByTestId("engine-off-notice")).toBeVisible();
    await expect(showPlan(page)).toHaveCount(0);
  });
});

test.describe("#1704 the plan", () => {
  test("Show plan stays off until a repository domain is chosen, and nothing is preselected", async ({ page }) => {
    await open(page, "/sets/" + OLD + "/twin", LOCAL);
    await expect(page.getByLabel("Repository domain")).toHaveValue("");
    await expect(showPlan(page)).toBeDisabled();
    await page.getByLabel("Repository domain").selectOption(DOMAIN);
    await expect(showPlan(page)).toBeEnabled();
  });

  test("the name is optional and its placeholder is the default the engine gives", async ({ page }) => {
    await open(page, "/sets/" + OLD + "/twin", LOCAL);
    await expect(page.getByLabel("Name of the twin (optional)")).toHaveAttribute("placeholder", "auth-config-incremental");
  });

  test("shows what carries over, what cannot, and what the first run costs", async ({ page }) => {
    await planWith(page, LOCAL);
    const plan = page.getByTestId("twin-plan");
    await expect(plan.getByTestId("twin-carries")).toBeVisible();
    for (const key of ["source", "schedule", "retention", "workflow"]) {
      await expect(plan.getByTestId("twin-carries").getByTestId("twin-item-" + key)).toBeVisible();
    }
    await expect(plan.getByTestId("twin-cannot-carry")).toBeVisible();
    for (const key of ["include", "completion", "validation", "local_path", "overrides"]) {
      await expect(plan.getByTestId("twin-cannot-carry").getByTestId("twin-item-" + key)).toBeVisible();
    }
    await expect(plan.getByTestId("twin-first-run")).toContainText("the first run reads all of /srv/auth-config");
    await expect(plan.getByTestId("twin-first-run")).toContainText("repository domain " + DOMAIN);
    await expect(plan.getByTestId("twin-first-run")).toContainText("artifact the old set holds stays where it is");
  });

  test("says the hooks run twice while both sets are enabled", async ({ page }) => {
    await planWith(page, LOCAL);
    await expect(page.getByTestId("twin-item-workflow")).toContainText("run twice a cycle");
  });

  test("names backup-set read-only on the delete_from_source line when the old set is not read-only", async ({ page }) => {
    await planWith(page, LOCAL);
    const line = page.getByTestId("twin-delete-from-source");
    await expect(line).toBeVisible();
    await expect(line).toContainText("backup-set read-only " + OLD + " on");
    await expect(line).toContainText("the twin never deletes anything");
  });

  test("a read-only old set has no delete_from_source line", async ({ page }) => {
    await planWith(page, LOCAL_READ_ONLY);
    await expect(page.getByTestId("twin-plan")).toBeVisible();
    await expect(page.getByTestId("twin-delete-from-source")).toHaveCount(0);
    await expect(page.getByTestId("twin-item-read_only")).toBeVisible();
  });

  test("says nothing was written and the plan is only a plan", async ({ page }) => {
    await planWith(page, LOCAL);
    await expect(page.getByTestId("twin-nothing-written")).toContainText("Nothing was written");
    await expect(page.getByTestId("twin-result")).toHaveCount(0);
  });

  test("a name typed in the form is the twin the plan names", async ({ page }) => {
    await planWith(page, LOCAL, DOMAIN, "auth-config-kopia");
    await expect(page.getByTestId("twin-plan")).toContainText("production/auth-config-kopia");
  });

  test("an undeclared domain is a refusal in words, not a blank", async ({ page }) => {
    await open(page, "/sets/" + OLD + "/twin", LOCAL);
    await page.getByLabel("Repository domain").selectOption(DOMAIN);
    await page.getByLabel("Name of the twin (optional)").fill("postgres-primary");
    await showPlan(page).click();
    await expect(page.getByTestId("twin-refusal")).toContainText("is already a backup set");
    await expect(page.getByTestId("twin-plan")).toHaveCount(0);
  });
});

test.describe("#1704 every action shows its command", () => {
  test("the plan command, then the same with the name once one is typed", async ({ page }) => {
    await open(page, "/sets/" + OLD + "/twin", LOCAL);
    await page.getByLabel("Repository domain").selectOption(DOMAIN);
    await expect(page.getByText("retnd backup-set twin production/auth-config --repository-domain primary-nas", { exact: true })).toBeVisible();
    await page.getByLabel("Name of the twin (optional)").fill("auth-config-kopia");
    await expect(
      page.getByText("retnd backup-set twin production/auth-config --repository-domain primary-nas --name auth-config-kopia", { exact: true })
    ).toBeVisible();
  });

  test("the create command carries --apply and is on the plan beside the button", async ({ page }) => {
    await planWith(page, LOCAL);
    await expect(
      page.getByTestId("twin-plan").getByText("retnd backup-set twin production/auth-config --repository-domain primary-nas --apply", { exact: true })
    ).toBeVisible();
  });
});
