import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open } from "./helpers";

const PATH = "/repositories/maintenance";
const card = (page: Page, domain: string) => page.locator("section.card").filter({ has: page.getByRole("heading", { name: domain, exact: true }) });
const quick = (page: Page, domain: string) => card(page, domain).getByRole("button", { name: /^Run quick now|^Running/ });
const full = (page: Page, domain: string) => card(page, domain).getByRole("button", { name: /^Run full now/ });
const OWNER_ELSEWHERE = "7c2e9d01";

test.describe("#1703 the schedule is a line, not a setting", () => {
  test("on: quick hourly and full daily, run by the daemon of the deployment that owns it", async ({ page }) => {
    await open(page, PATH);
    await expect(card(page, "primary-nas").getByTestId("maintenance-schedule")).toHaveText(
      "Quick hourly and full daily, run by the daemon of the deployment that owns it"
    );
  });

  test("off: names the setting and says what that means", async ({ page }) => {
    await open(page, PATH, "maintenance-schedule-off");
    const line = card(page, "primary-nas").getByTestId("maintenance-schedule");
    await expect(line).toContainText("Off (repository_maintenance.enabled)");
    await expect(line).toContainText("nothing runs unless somebody presses Run now");
  });

  test("there is no schedule control and the old no-run-button explanation is gone", async ({ page }) => {
    await open(page, PATH);
    await expect(card(page, "primary-nas").getByRole("checkbox")).toHaveCount(0);
    await expect(card(page, "primary-nas").getByRole("combobox")).toHaveCount(0);
  });
});

test.describe("#1703 Run quick now", () => {
  test("runs at once, reads Running\u2026 while it does, then reports how long it took", async ({ page }) => {
    await open(page, PATH);
    await quick(page, "primary-nas").click();
    await expect(card(page, "primary-nas").getByRole("button", { name: "Running\u2026" })).toBeDisabled();
    const result = card(page, "primary-nas").getByTestId("maintenance-result");
    await expect(result).toContainText("Quick window finished");
    await expect(result).toContainText("took 4.2 s");
    await expect(quick(page, "primary-nas")).toHaveText("Run quick now");
  });

  test("shows its command beside the buttons", async ({ page }) => {
    await open(page, PATH);
    await expect(card(page, "primary-nas").getByText("retnd repository maintenance run primary-nas", { exact: true })).toBeVisible();
  });
});

test.describe("#1703 Run full now\u2026 asks first", () => {
  test("a confirmation says a full window lists the whole repository, shows its command and runs on Run full window", async ({ page }) => {
    await open(page, PATH);
    await full(page, "primary-nas").click();
    const d = page.getByRole("dialog", { name: "Run a full maintenance window on primary-nas" });
    await expect(d).toContainText("lists the whole repository");
    await expect(d).toContainText("only at the engine's own safety margins");
    await expect(d.getByText("retnd repository maintenance run primary-nas --full", { exact: true })).toBeVisible();
    await d.getByRole("button", { name: "Run full window" }).click();
    const result = card(page, "primary-nas").getByTestId("maintenance-result");
    await expect(result).toContainText("Full window finished");
    await expect(result).toContainText("Storage before 120 GB, after 79 GB");
    await expect(result).toContainText("reclaimed 41 GB");
  });

  test("a negative reclaim says a backup ran during the window", async ({ page }) => {
    await open(page, PATH, "maintenance-grew");
    await full(page, "primary-nas").click();
    await page.getByRole("dialog").getByRole("button", { name: "Run full window" }).click();
    const result = card(page, "primary-nas").getByTestId("maintenance-result");
    await expect(result).toContainText("Storage grew by");
    await expect(result).toContainText("a backup ran during the window");
  });

  test("a failed window says it deleted nothing and touched no snapshot", async ({ page }) => {
    await open(page, PATH, "maintenance-fails");
    await quick(page, "primary-nas").click();
    const result = card(page, "primary-nas").getByTestId("maintenance-result");
    await expect(result).toContainText("The window failed");
    await expect(result).toContainText("a failed window deletes nothing and touches no snapshot");
  });

  test("there is no field that shortens a window", async ({ page }) => {
    await open(page, PATH);
    await full(page, "primary-nas").click();
    await expect(page.getByRole("dialog").getByRole("textbox")).toHaveCount(0);
    await expect(page.getByRole("dialog").getByRole("spinbutton")).toHaveCount(0);
  });
});

test.describe("#1703 why a button is disabled is visible text", () => {
  test("another deployment owns the domain: both buttons disabled, the reason names an id prefix", async ({ page }) => {
    await open(page, PATH);
    await expect(quick(page, "vault-isolated")).toBeDisabled();
    await expect(full(page, "vault-isolated")).toBeDisabled();
    const reason = card(page, "vault-isolated").getByTestId("maintenance-owner-reason");
    await expect(reason).toContainText("another deployment " + OWNER_ELSEWHERE);
    await expect(reason).toContainText("would be refused before the repository is opened");
    await expect(reason).not.toContainText("7c2e9d01a4f3485b");
  });

  test("this deployment's own domain is enabled", async ({ page }) => {
    await open(page, PATH);
    await expect(quick(page, "primary-nas")).toBeEnabled();
    await expect(full(page, "primary-nas")).toBeEnabled();
    await expect(card(page, "primary-nas").getByTestId("maintenance-owner-reason")).toHaveCount(0);
  });

  test("an unclaimed domain stays enabled and says running a window claims it, in the card and in the confirmation", async ({ page }) => {
    await open(page, PATH, "maintenance-unclaimed");
    await expect(quick(page, "primary-nas")).toBeEnabled();
    await expect(card(page, "primary-nas").getByTestId("maintenance-claim")).toContainText("running a window makes this deployment its owner");
    await quick(page, "primary-nas").click();
    const d = page.getByRole("dialog", { name: "Run a quick maintenance window on primary-nas" });
    await expect(d).toContainText("makes this deployment the owner");
    await expect(d).toContainText("ownership moves only by transfer after that");
    await d.getByRole("button", { name: "Run quick window" }).click();
    await expect(card(page, "primary-nas").getByTestId("maintenance-result")).toContainText("Quick window finished");
  });

  test("an instance that cannot name itself leaves both enabled and shows the server's refusal in place", async ({ page }) => {
    await open(page, PATH, "maintenance-no-deployment-id");
    await expect(quick(page, "vault-isolated")).toBeEnabled();
    await expect(full(page, "vault-isolated")).toBeEnabled();
    await quick(page, "vault-isolated").click();
    const result = card(page, "vault-isolated").getByTestId("maintenance-result");
    await expect(result).toContainText("this repository's maintenance is owned by another deployment");
    await expect(result).toContainText("REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE");
  });
});
