import { expect, test } from "@playwright/test";
import { rail } from "./1703-wizard-steps";
import { declareHome, domainId, echo, finish, location, passphrase, refusal, toDomainStep, toReview } from "./1707-wizard-steps";

test.describe("#1707 every refusal of the first create is shown with the engine's sentence", () => {
  test("INVALID_REQUEST: a location that is not absolute is refused with the sentence that says so, and nothing is configured", async ({ page }) => {
    await toDomainStep(page);
    await declareHome(page, "data/backups");
    await toReview(page);
    await finish(page).click();
    await expect(refusal(page)).toHaveAttribute("data-code", "INVALID_REQUEST");
    await expect(refusal(page)).toContainText('the repository location "data/backups" is not an absolute path');
    await expect(page).toHaveURL(/\/sets\/new/);
    await refusal(page).getByRole("button", { name: "Back to Repository" }).click();
    await location(page).fill("/data/backups");
    await toReview(page);
    await finish(page).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

  test("REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE with a passphrase reference offers to declare the domain without claiming maintenance, and the echo and review follow", async ({ page }) => {
    await toDomainStep(page, "first-run-maintained-elsewhere");
    await declareHome(page);
    await passphrase(page, "file").check();
    await page.getByLabel("Passphrase file on this machine").fill("/srv/exported/home.passphrase");
    await toReview(page);
    await finish(page).click();
    await expect(refusal(page)).toHaveAttribute("data-code", "REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE");
    await expect(refusal(page)).toContainText("holds maintenance for home, and ownership moves by transfer, never by declaration");
    await expect(echo(page)).not.toContainText("--repository-owner");
    await refusal(page).getByRole("button", { name: "Declare it without claiming maintenance" }).click();
    await expect(refusal(page)).toHaveCount(0);
    await expect(echo(page)).toContainText(
      "--repository-passphrase-file /srv/exported/home.passphrase --repository-location /data/backups --repository-owner another-instance"
    );
    await expect(page.getByTestId("review-domain")).toContainText("another instance keeps its maintenance");
    await finish(page).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

  test("REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE with a generated passphrase asks for the passphrase that repository already has, since a generated one can't open it", async ({ page }) => {
    await toDomainStep(page, "first-run-maintained-elsewhere");
    await declareHome(page);
    await toReview(page);
    await finish(page).click();
    await expect(refusal(page)).toHaveAttribute("data-code", "REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE");
    await expect(refusal(page)).toContainText("a passphrase generated here can't open it");
    await expect(refusal(page).getByRole("button", { name: "Declare it without claiming maintenance" })).toHaveCount(0);
    await refusal(page).getByRole("button", { name: "Name its existing passphrase" }).click();
    await expect(passphrase(page, "file")).toBeChecked();
    await expect(page.getByTestId("declaration-elsewhere")).toContainText("another instance keeps its maintenance");
    await expect(rail(page, "Consistency")).toBeDisabled();
    await passphrase(page, "generate").check();
    await expect(page.getByTestId("declaration-missing")).toContainText("the passphrase that repository already has");
    await expect(rail(page, "Consistency")).toBeDisabled();
    await passphrase(page, "file").check();
    await page.getByLabel("Passphrase file on this machine").fill("/srv/exported/home.passphrase");
    await expect(rail(page, "Consistency")).toBeEnabled();
    await toReview(page);
    await expect(echo(page)).toContainText(
      "--repository-passphrase-file /srv/exported/home.passphrase --repository-location /data/backups --repository-owner another-instance"
    );
    await expect(echo(page)).not.toContainText("--generate-repository-passphrase");
    await expect(page.getByTestId("review-domain")).not.toContainText("DEGRADED");
    await finish(page).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

  test("REPOSITORY_SECRETS_DIRECTORY_UNSAFE says what to fix, and a file reference still finishes", async ({ page }) => {
    await toDomainStep(page, "first-run-secrets-unsafe");
    await declareHome(page);
    await toReview(page);
    await finish(page).click();
    await expect(refusal(page)).toHaveAttribute("data-code", "REPOSITORY_SECRETS_DIRECTORY_UNSAFE");
    await expect(refusal(page)).toContainText("can be written by another account, so nothing was generated");
    await refusal(page).getByRole("button", { name: "Back to Repository" }).click();
    await passphrase(page, "file").check();
    await page.getByLabel("Passphrase file on this machine").fill("/etc/retnd/home.passphrase");
    await toReview(page);
    await finish(page).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

  test("REPOSITORY_PASSPHRASE_EXISTS is never reused: another id finishes", async ({ page }) => {
    await toDomainStep(page, "first-run-passphrase-exists");
    await declareHome(page);
    await toReview(page);
    await finish(page).click();
    await expect(refusal(page)).toHaveAttribute("data-code", "REPOSITORY_PASSPHRASE_EXISTS");
    await expect(refusal(page)).toContainText("a passphrase is never written over; move it aside or choose another id");
    await refusal(page).getByRole("button", { name: "Back to Repository" }).click();
    await domainId(page).fill("home-2");
    await toReview(page);
    await finish(page).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

  test("INCREMENTAL_ENGINE_DISABLED is the gate notice, not a form error", async ({ page }) => {
    await toDomainStep(page, "first-run-engine-off");
    await declareHome(page);
    await toReview(page);
    await finish(page).click();
    await expect(page.getByTestId("engine-off-notice")).toContainText("Incremental backup is turned off in this deployment");
    await expect(refusal(page)).toHaveCount(0);
  });

  test("REPOSITORY_DOMAIN_EXISTS on a configured deployment says to leave the declaration out and pick the domain", async ({ page }) => {
    await toDomainStep(page, "default");
    await page.getByRole("radio", { name: /Define a new domain/ }).check();
    await domainId(page).fill("primary-nas");
    await toReview(page);
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(refusal(page)).toHaveAttribute("data-code", "REPOSITORY_DOMAIN_EXISTS");
    await expect(refusal(page)).toContainText("primary-nas");
    await expect(refusal(page)).toContainText("leave the declaration out to store this set in the domain that is already there");
    await refusal(page).getByRole("button", { name: "Back to Repository" }).click();
    await page.getByRole("radio", { name: /^primary-nas/ }).check();
    await toReview(page);
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

});
