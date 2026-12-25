import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const S = "assurance-default-untested";

test("#1820 #1825 #1827 the tree names the Assurance, Reads, Drives and Storage prices panels in page order", async ({ page }) => {
  await open(page, "/settings", S, { wire: true });
  const tree = page.getByRole("tree", { name: "Settings panels" });
  await expect(tree).toBeVisible();

  const labels = await tree.getByRole("treeitem").evaluateAll((els) => els.map((e) => (e.textContent ?? "").trim()));
  const at = labels.indexOf("Assurance");
  expect(at).toBeGreaterThan(-1);
  expect(labels.slice(at, at + 4)).toEqual(["Assurance", "Reads", "Drives", "Storage prices"]);

  await tree.getByRole("treeitem", { name: "Reads" }).click();
  await expect(page).toHaveURL(/#reads$/);
  await expect(page.locator("#reads")).toBeInViewport();
});
