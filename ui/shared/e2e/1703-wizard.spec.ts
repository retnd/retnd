import { expect, test } from "@playwright/test";
import { open } from "./helpers";
import { chooseLocalDirectory, engineChoice, kind, proveSshSource, rail } from "./1703-wizard-steps.spec";

const LOCAL_REASON = "a local_volume source can be walked in bounded memory, so a new set takes incremental snapshots of it";
const SFTP_REASON = "a sftp source cannot be walked in bounded memory, so a new set copies its finished files with the artifact engine";

test.describe("#1703 step 1 asks where the data is", () => {
  test("offers a directory on this machine and another machine over SSH, and opens on SSH", async ({ page }) => {
    await open(page, "/sets/new");
    await expect(kind(page, "ssh")).toBeChecked();
    await expect(kind(page, "local")).not.toBeChecked();
    await expect(page.getByLabel("Server hostname")).toBeVisible();
  });

  test("a directory on this machine drops the host, port, user and key fields", async ({ page }) => {
    await open(page, "/sets/new");
    await kind(page, "local").check();
    await expect(page.getByLabel("Server hostname")).toHaveCount(0);
    await expect(page.getByLabel("SSH port")).toHaveCount(0);
    await expect(page.getByLabel("Username")).toHaveCount(0);
    await expect(page.getByLabel("Directory to back up")).toBeVisible();
  });

  test("step 2 for a directory says the engine lists it when the set is saved, and has no button to press", async ({ page }) => {
    await open(page, "/sets/new");
    await chooseLocalDirectory(page);
    await rail(page, "Connection test").click();
    await expect(page.getByText(/lists the directory itself when the set is saved/i)).toBeVisible();
    await expect(page.getByText(/refuses the save if it cannot/i)).toBeVisible();
    await expect(page.getByRole("button", { name: /^Test connection$/ })).toHaveCount(0);
    await expect(rail(page, "Engine")).toBeEnabled();
  });
});

test.describe("#1703 the Engine step opens on the engine's answer", () => {
  test("a directory is suggested Incremental, with the route's own sentence under the two choices", async ({ page }) => {
    await open(page, "/sets/new");
    await chooseLocalDirectory(page);
    await rail(page, "Engine").click();
    await expect(engineChoice(page, "kopia")).toBeChecked();
    const chip = page.getByTestId("engine-suggested");
    await expect(chip).toHaveText("Suggested for this source");
    await expect(page.locator("label", { has: chip }).getByRole("radio")).toHaveAccessibleName(/Incremental/);
    await expect(page.getByTestId("engine-reason")).toHaveText(LOCAL_REASON);
  });

  test("an SSH source is suggested Artifact, with the route's own sentence", async ({ page }) => {
    await open(page, "/sets/new");
    await proveSshSource(page);
    await rail(page, "Engine").click();
    await expect(engineChoice(page, "artifact")).toBeChecked();
    await expect(page.locator("label", { has: page.getByTestId("engine-suggested") }).getByRole("radio")).toHaveAccessibleName(/Artifact/);
    await expect(page.getByTestId("engine-reason")).toHaveText(SFTP_REASON);
  });

  test("changing the kind on step 1 moves the suggestion until the person has picked an engine", async ({ page }) => {
    await open(page, "/sets/new");
    await chooseLocalDirectory(page);
    await rail(page, "Engine").click();
    await expect(engineChoice(page, "kopia")).toBeChecked();
    await rail(page, "Source").click();
    await kind(page, "ssh").check();
    await proveSshSource(page);
    await rail(page, "Engine").click();
    await expect(engineChoice(page, "artifact")).toBeChecked();
    await engineChoice(page, "kopia").check();
    await rail(page, "Source").click();
    await kind(page, "local").check();
    await kind(page, "ssh").check();
    await rail(page, "Engine").click();
    await expect(engineChoice(page, "kopia")).toBeChecked();
  });

  test("Incremental on an SSH source draws a refusal-toned notice and leaves Save enabled", async ({ page }) => {
    await open(page, "/sets/new");
    await proveSshSource(page);
    await rail(page, "Engine").click();
    await engineChoice(page, "kopia").check();
    const notice = page.getByTestId("engine-ssh-incremental-notice");
    await expect(notice).toContainText("runs of that set are refused because the source cannot be walked in bounded memory");
    await expect(notice).toHaveAttribute("data-tone", "danger");
    await rail(page, "Repository").click();
    await page.getByRole("radio", { name: /primary-nas/ }).check();
    await rail(page, "Retention").click();
    await page.getByRole("checkbox", { name: /remote backup will be removed only after/i }).check();
    await rail(page, "Review").click();
    await expect(page.getByRole("button", { name: /^Save & enable$/ })).toBeEnabled();
  });

  test("the permanent warning stays under the choices", async ({ page }) => {
    await open(page, "/sets/new");
    await chooseLocalDirectory(page);
    await rail(page, "Engine").click();
    await expect(page.getByText("A set's history belongs to its engine")).toBeVisible();
  });

  test("an engine that is off is explained by the route's sentence, and Incremental stays selectable", async ({ page }) => {
    await open(page, "/sets/new", "engine-off");
    await chooseLocalDirectory(page);
    await rail(page, "Engine").click();
    await expect(page.getByTestId("engine-reason")).toHaveText(
      "the incremental engine is turned off in this deployment, so a new set copies finished files with the artifact engine"
    );
    await expect(engineChoice(page, "artifact")).toBeChecked();
    await expect(engineChoice(page, "kopia")).toBeEnabled();
    await expect(page.getByTestId("engine-off-notice")).toHaveCount(0);
  });

  test("a save the engine refuses shows the longer banner, in place, with the server's sentence", async ({ page }) => {
    await open(page, "/sets/new", "engine-off");
    await chooseLocalDirectory(page);
    await rail(page, "Engine").click();
    await engineChoice(page, "kopia").check();
    await rail(page, "Repository").click();
    await page.getByRole("radio", { name: /Define a new domain/ }).check();
    await page.getByLabel("New domain id").fill("vault");
    await rail(page, "Retention").click();
    await page.getByRole("checkbox", { name: /remote backup will be removed only after/i }).check();
    await rail(page, "Review").click();
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    const banner = page.getByTestId("engine-off-notice");
    await expect(banner).toContainText("Incremental backup is turned off in this deployment");
    await expect(banner).toContainText("incremental_engine.enabled is false in config.yaml");
  });
});

test.describe("#1703 the review step and the save", () => {
  test("says which engine this is, that it was chosen from the route's answer and that it is fixed once saved", async ({ page }) => {
    await open(page, "/sets/new");
    await chooseLocalDirectory(page);
    await rail(page, "Engine").click();
    await rail(page, "Repository").click();
    await page.getByRole("radio", { name: /primary-nas/ }).check();
    await rail(page, "Retention").click();
    await page.getByRole("checkbox", { name: /remote backup will be removed only after/i }).check();
    await rail(page, "Review").click();
    const line = page.getByTestId("review-engine");
    await expect(line).toContainText("Incremental");
    await expect(line).toContainText("chosen from what GET /backup-sets/defaults answered");
    await expect(line).toContainText("fixed once saved");
  });

  test("saves a directory source as a local, incremental set and shows its command", async ({ page }) => {
    await open(page, "/sets/new");
    await chooseLocalDirectory(page, "photos", "/srv/photos");
    await rail(page, "Repository").click();
    await page.getByRole("radio", { name: /primary-nas/ }).check();
    await rail(page, "Retention").click();
    await page.getByRole("checkbox", { name: /remote backup will be removed only after/i }).check();
    await rail(page, "Review").click();
    await expect(page.getByText(/retnd backup-set create api\/photos .*--remote-type local/)).toBeVisible();
    await expect(page.getByText(/retnd backup-set create api\/photos .*--engine kopia/)).toBeVisible();
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(page).toHaveURL(/\/sets$/);
    await expect(page.getByText("photos").first()).toBeVisible();
  });
});

test.describe("#1703 the Repository step on a fresh install", () => {
  test("says there is nothing to pick, links to Define a repository domain in a new tab and offers Re-read", async ({ page }) => {
    await open(page, "/sets/new", "empty");
    await chooseLocalDirectory(page);
    await rail(page, "Repository").click();
    const none = page.getByTestId("domain-none");
    await expect(none).toContainText("No repository domain is declared yet");
    const link = none.getByRole("link", { name: "Define a repository domain" });
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("href", /\/repositories\/new$/);
    await expect(none.getByRole("button", { name: "Re-read" })).toBeVisible();
  });
});
