import { expect, test } from "@playwright/test";
import { open } from "./helpers";

test("the read plan's GB a day and its share of the rated TB a year add up by hand (#1825 #1826)", async ({ page }) => {
  await open(page, "/settings");
  const text = (await page.getByTestId("cost-drive_life").textContent()) ?? "";
  const perDay = /reads about ([\d.]+) GB a day/.exec(text);
  const share = /([\d.]+)% of the (\d+) TB a year/.exec(text);
  expect(perDay, text).not.toBeNull();
  expect(share, text).not.toBeNull();
  const byHand = (Number(perDay![1]) * 365) / (Number(share![2]) * 1000) * 100;
  expect(Math.abs(byHand - Number(share![1])), "by hand " + byHand.toFixed(2) + "% against shown " + share![1] + "%").toBeLessThan(0.2);
});

test("the Reads card and the read plan show the same daily budget (#1825)", async ({ page }) => {
  await open(page, "/settings");
  const plan = (await page.getByTestId("cost-drive_life").textContent()) ?? "";
  const cap = /cap it at ([\d.]+ [A-Z]+) a day/.exec(plan);
  const card = (await page.getByTestId("reads-budget").textContent()) ?? "";
  expect(cap, plan).not.toBeNull();
  expect(card).toContain("Daily budget " + cap![1]);
});

test("the cost page says what a GB is, because some providers bill per GiB (#1827)", async ({ page }) => {
  await open(page, "/storage-costs");
  await expect(page.getByTestId("cost-units")).toContainText("A GB here is 1,000,000,000 bytes");
  await expect(page.getByTestId("cost-units")).toContainText("1,073,741,824");
});
