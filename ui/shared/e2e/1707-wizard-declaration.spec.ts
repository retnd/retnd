import { expect, test } from "@playwright/test";
import { engineChoice, rail } from "./1703-wizard-steps";
import { declareHome, domainId, echo, finish, isolation, location, passphrase, toDomainStep, toReview } from "./1707-wizard-steps";

const DROPPED = "A domain nothing declares yet is created when this set first runs";

test.describe("#1707 a fresh install's wizard declares the domain its first set names", () => {
  test("the domain step opens on a new domain, with isolated and a generated passphrase ticked and the reason for isolated beside it", async ({ page }) => {
    await toDomainStep(page);
    await expect(page.getByRole("radio", { name: /Define a new domain/ })).toBeChecked();
    await expect(isolation(page, "isolated")).toBeChecked();
    await expect(isolation(page, "shared")).not.toBeChecked();
    await expect(page.getByTestId("isolation-why")).toContainText("hands its key and its content to every set that joins it");
    await expect(passphrase(page, "generate")).toBeChecked();
    await expect(page.getByTestId("passphrase-generated-note")).toContainText("never shown");
    await expect(location(page)).toBeVisible();
    await expect(page.getByText(DROPPED)).toHaveCount(0);
  });

  test("the step is not finished until the domain has an id and a location", async ({ page }) => {
    await toDomainStep(page);
    await domainId(page).fill("home");
    await location(page).fill("");
    await expect(rail(page, "Consistency")).toBeDisabled();
    await expect(page.getByTestId("declaration-missing")).toContainText("Where the repository is stored");
    await location(page).fill("/data/backups");
    await expect(rail(page, "Consistency")).toBeEnabled();
  });

  test("a file reference replaces the generated passphrase and needs its path", async ({ page }) => {
    await toDomainStep(page);
    await declareHome(page);
    await passphrase(page, "file").check();
    await expect(page.getByTestId("passphrase-generated-note")).toHaveCount(0);
    await expect(rail(page, "Consistency")).toBeDisabled();
    await page.getByLabel("Passphrase file on this machine").fill("/etc/retnd/home.passphrase");
    await expect(rail(page, "Consistency")).toBeEnabled();
    await passphrase(page, "env").check();
    await page.getByLabel("Passphrase environment variable").fill("RETND_HOME_PASSPHRASE");
    await expect(rail(page, "Consistency")).toBeEnabled();
  });

  test("review names the domain, says the passphrase was generated and is never shown, and that it reads DEGRADED until export and confirm-export", async ({ page }) => {
    await toDomainStep(page);
    await declareHome(page);
    await toReview(page);
    const review = page.getByTestId("review-domain");
    await expect(review).toContainText("home");
    await expect(review).toContainText("isolated");
    await expect(review).toContainText("/data/backups");
    await expect(review).toContainText("generated on this machine and is never shown");
    await expect(review).toContainText("reads DEGRADED until");
    await expect(review).toContainText("repository passphrase export");
    await expect(review).toContainText("confirm-export");
    await expect(page.getByText(DROPPED)).toHaveCount(0);
  });

  test("the echo is the CLI's own declaration, flag for flag", async ({ page }) => {
    await toDomainStep(page);
    await declareHome(page);
    await toReview(page);
    await expect(echo(page)).toContainText(
      "--repository-domain home --repository-isolation isolated --generate-repository-passphrase --repository-location /data/backups"
    );
    await expect(echo(page)).not.toContainText("--repository-owner");
  });

  test("a reference echoes its flag and the review says keeping it is yours, with no DEGRADED line", async ({ page }) => {
    await toDomainStep(page);
    await declareHome(page);
    await isolation(page, "shared").check();
    await passphrase(page, "env").check();
    await page.getByLabel("Passphrase environment variable").fill("RETND_HOME_PASSPHRASE");
    await toReview(page);
    await expect(echo(page)).toContainText(
      "--repository-domain home --repository-isolation shared --repository-passphrase-env RETND_HOME_PASSPHRASE --repository-location /data/backups"
    );
    await expect(echo(page)).not.toContainText("--generate-repository-passphrase");
    const review = page.getByTestId("review-domain");
    await expect(review).toContainText("RETND_HOME_PASSPHRASE");
    await expect(review).toContainText("keeping it is yours");
    await expect(review).not.toContainText("DEGRADED");
  });

  test("Finish setup sends the declaration, and the deployment then lists the domain as declared with a generated passphrase", async ({ page }) => {
    await toDomainStep(page);
    await declareHome(page);
    await toReview(page);
    await finish(page).click();
    await expect(page).toHaveURL(/\/sets$/);
    await expect(page.getByText("photos").first()).toBeVisible();
    await page.getByRole("link", { name: "Repositories" }).first().click();
    const row = page.getByRole("row").filter({ has: page.getByText("home", { exact: true }) });
    await expect(row).toBeVisible();
    await expect(row.getByTestId("custody")).toHaveAttribute("data-state", "generated");
  });
});

test.describe("#1707 a configured deployment's wizard declares a new domain the same way", () => {
  test("a new domain is stored under the backup root, so the step asks no location and the echo carries none", async ({ page }) => {
    await toDomainStep(page, "default");
    await page.getByRole("radio", { name: /Define a new domain/ }).check();
    await domainId(page).fill("photos-store");
    await expect(location(page)).toHaveCount(0);
    await expect(page.getByTestId("declaration-location")).toContainText("/data/backups");
    await toReview(page);
    await expect(echo(page)).toContainText("--repository-domain photos-store --repository-isolation isolated --generate-repository-passphrase");
    await expect(echo(page)).not.toContainText("--repository-location");
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

  test("joining a declared domain sends no declaration", async ({ page }) => {
    await toDomainStep(page, "default");
    await page.getByRole("radio", { name: /primary-nas/ }).check();
    await expect(page.getByRole("radiogroup", { name: "Isolation" })).toHaveCount(0);
    await toReview(page);
    await expect(echo(page)).toContainText("--repository-domain primary-nas");
    await expect(echo(page)).not.toContainText("--repository-isolation");
    await expect(page.getByTestId("review-domain")).toContainText("joins primary-nas");
  });
});

test.describe("#1707 the first-run wizard has no list of domains to read", () => {
  test("it says this set declares the first one instead of reporting a failed read", async ({ page }) => {
    await toDomainStep(page);
    await expect(page.getByTestId("domain-first-run")).toContainText("declares the first one");
    await expect(page.getByText("The declared domains could not be read")).toHaveCount(0);
  });
});

test.describe("#1707 a fresh install served on its default settings declares the domain and its backup root", () => {
  test("with no domain to join and no backup root it opens on a new domain and needs the location", async ({ page }) => {
    await toDomainStep(page, "fresh-defaults");
    await expect(page.getByRole("radio", { name: /Define a new domain/ })).toBeChecked();
    await expect(page.getByTestId("domain-none")).toContainText("define a new one below");
    await domainId(page).fill("home");
    await location(page).fill("");
    await expect(rail(page, "Consistency")).toBeDisabled();
    await expect(page.getByTestId("declaration-missing")).toContainText("Where the repository is stored");
    await location(page).fill("/data/backups");
    await toReview(page);
    await expect(echo(page)).toContainText(
      "--repository-domain home --repository-isolation isolated --generate-repository-passphrase --repository-location /data/backups"
    );
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(page).toHaveURL(/\/sets$/);
  });
});

test.describe("#1707 an incremental set sends none of the artifact engine's keys", () => {
  test("the Source step asks no filename patterns once the set is incremental, and the artifact engine brings the field back", async ({ page }) => {
    await toDomainStep(page);
    await rail(page, "Source").click();
    await expect(page.getByLabel("Filename patterns to back up")).toHaveCount(0);
    await expect(page.getByTestId("source-include-incremental")).toContainText("snapshots everything under this directory");
    await rail(page, "Engine").click();
    await engineChoice(page, "artifact").check();
    await rail(page, "Source").click();
    await expect(page.getByLabel("Filename patterns to back up")).toBeVisible();
    await expect(page.getByTestId("source-include-incremental")).toHaveCount(0);
  });

  test("the Retention step asks no NAS destination for it, and the echo carries no --local-path, --include or --completion-strategy", async ({ page }) => {
    await toDomainStep(page);
    await declareHome(page);
    await rail(page, "Retention").click();
    await expect(page.getByLabel("NAS destination")).toHaveCount(0);
    await expect(page.getByTestId("incremental-storage")).toContainText("home");
    await toReview(page);
    await expect(echo(page)).not.toContainText("--local-path");
    await expect(echo(page)).not.toContainText("--include");
    await expect(echo(page)).not.toContainText("--completion-strategy");
    await finish(page).click();
    await expect(page).toHaveURL(/\/sets$/);
  });
});
