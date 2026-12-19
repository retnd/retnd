import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const SCENARIO = "encryption-external-rotation";
const KEY = "mk-2026-05-05-a";

test.describe("#1707 key-banner-sentence", () => {
  test("the missing-key banner on Settings reads as two sentences", async ({ page }) => {
    await open(page, "/settings", SCENARIO);
    const card = page.locator("[data-encryption-card]");
    await expect(card.getByText("A required key cannot be resolved: " + KEY)).toBeVisible();
    const body = card.getByText(/Copies that need it are refused rather than written in plaintext/);
    await expect(body).toHaveText(
      "the key file is missing from this host. Copies that need it are refused rather than written in plaintext, and nothing was deleted."
    );
  });
});
