import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open, row } from "./helpers";
import { openAgents, tokenRow } from "./1351-agents";
import { LOCAL, TWIN, createTwin, planWith } from "./1704-twin-steps";

interface Case {
  name: string;
  prepare(page: Page): Promise<Locator>;
  dialog: string | RegExp;
  closesOnEscape?: boolean;
}

const STRANDED = "xk-2026-06-14-a";
const MANAGED_SUPERSEDED = "mk-2026-09-03-a";
const PG = "postgres-prod-20260828.dump.zst";
const SET = "production/postgres-primary";
const SNAPSHOT = "/sets/" + SET + "/snapshots/run-2026-09-13-0400";

const keyRow = (c: Locator, id: string) => c.locator('tr[data-key-id="' + id + '"]');

async function encryption(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator("[data-encryption-card]");
  await expect(c).toBeVisible();
  await expect(c.getByRole("switch")).toBeVisible();
  return c;
}

async function keys(page: Page, scenario: string): Promise<Locator> {
  const c = await encryption(page, scenario);
  await expect(c.locator("tr[data-key-id]").first()).toBeVisible();
  return c;
}

const cases: Case[] = [
  {
    name: "Reinstate a quarantined backup",
    dialog: "Reinstate this backup",
    prepare: async (page) => {
      await open(page, "/quarantine");
      return page.getByRole("button", { name: /^Reinstate/ }).first();
    }
  },
  {
    name: "Remove a backup set configuration",
    dialog: "Remove backup set configuration",
    prepare: async (page) => {
      await open(page, "/sets");
      return page.getByRole("button", { name: /^Remove/ }).first();
    }
  },
  {
    name: "Make a destination the default",
    dialog: /^Make .* the default destination\?$/,
    prepare: async (page) => {
      await open(page, "/settings");
      return page.locator("button:enabled", { hasText: "Make default" }).first();
    }
  },
  {
    name: "Create a twin backup set",
    dialog: "Create " + TWIN,
    prepare: async (page) => {
      await planWith(page, LOCAL);
      return createTwin(page);
    }
  },
  {
    name: "Rebuild the catalog",
    dialog: "Rebuild catalog",
    prepare: async (page) => {
      await open(page, "/catalog-recovery", "catalog-recovery");
      await page.getByRole("button", { name: "Scan backup storage" }).click();
      const rebuild = page.getByRole("button", { name: "Rebuild catalog", exact: true });
      await expect(rebuild).toBeVisible();
      return rebuild;
    }
  },
  {
    name: "Retention preview",
    dialog: "Retention preview",
    closesOnEscape: false,
    prepare: async (page) => {
      await open(page, "/sets/" + SET, "retention-additional");
      return page.getByRole("button", { name: "Preview retention plan" });
    }
  },
  {
    name: "Enable retained-copy encryption",
    dialog: "Enable retained-copy encryption",
    prepare: async (page) => (await encryption(page, "default")).getByRole("switch")
  },
  {
    name: "Turn encryption off",
    dialog: "Turn encryption off?",
    prepare: async (page) => (await encryption(page, "encryption-on")).getByRole("switch")
  },
  {
    name: "Rotate the managed key",
    dialog: "Rotate the managed key?",
    prepare: async (page) => (await encryption(page, "encryption-on")).getByRole("button", { name: "Rotate key" })
  },
  {
    name: "Use an external key reference",
    dialog: "Use an external key reference",
    prepare: async (page) => (await encryption(page, "encryption-on")).getByRole("button", { name: "Use an external key reference instead" })
  },
  {
    name: "Remove the encryption block",
    dialog: "Remove the encryption block?",
    prepare: async (page) => (await encryption(page, "encryption-on")).getByRole("button", { name: "Remove the policy block" })
  },
  {
    name: "Export recovery bundle",
    dialog: /bundle/i,
    prepare: async (page) => (await encryption(page, "encryption-on")).getByRole("button", { name: "Export recovery bundle" }).first()
  },
  {
    name: "Supersede a key",
    dialog: "Supersede " + STRANDED + "?",
    prepare: async (page) => keyRow(await keys(page, "encryption-external-rotation"), STRANDED).getByRole("button", { name: "Supersede" })
  },
  {
    name: "Forget a kept reference",
    dialog: "Forget this reference?",
    prepare: async (page) => (await keys(page, "encryption-external-forgettable")).locator("[data-kept-reference]").nth(1).getByRole("button", { name: "Forget" })
  },
  {
    name: "Retire a key",
    dialog: "Retire " + MANAGED_SUPERSEDED + "?",
    prepare: async (page) => keyRow(await keys(page, "encryption-external-rotation"), MANAGED_SUPERSEDED).getByRole("button", { name: "Retire" })
  },
  {
    name: "Re-encrypt the copies under a key",
    dialog: "Re-encrypt the copies under " + MANAGED_SUPERSEDED,
    prepare: async (page) => keyRow(await keys(page, "encryption-external-rotation"), MANAGED_SUPERSEDED).getByRole("button", { name: "Re-encrypt…" })
  },
  {
    name: "Change the suite",
    dialog: "Change the suite",
    prepare: async (page) => (await encryption(page, "encryption-suite-change")).getByRole("radio", { name: /^age-pq\/v1/ })
  },
  {
    name: "Verify recoverable",
    dialog: /^Verify recoverable/,
    prepare: async (page) => {
      await open(page, "/backups", "encryption-on");
      await row(page, PG).click();
      const copies = page.getByRole("region", { name: "Copies" });
      await expect(copies).toBeVisible();
      return copies.getByRole("button", { name: "Verify recoverable" });
    }
  },
  {
    name: "Revoke an agent token",
    dialog: "Revoke agent:nightly-triage?",
    prepare: async (page) => {
      await openAgents(page);
      return tokenRow(page, "nightly-triage").getByRole("button", { name: "Revoke agent:nightly-triage" });
    }
  },
  {
    name: "Remove a recovery-test validator",
    dialog: "Remove validator billing-dump",
    prepare: async (page) => {
      await open(page, "/settings");
      return page.getByRole("region", { name: "Recovery-test validators" }).getByRole("button", { name: "Remove billing-dump" });
    }
  },
  {
    name: "Place a hold on one snapshot",
    dialog: "Place a hold",
    prepare: async (page) => {
      await open(page, SNAPSHOT);
      return page.getByRole("button", { name: /Place hold/ });
    }
  },
  {
    name: "Release a hold on one snapshot",
    dialog: "Release this hold",
    prepare: async (page) => {
      await open(page, SNAPSHOT);
      await page.getByRole("button", { name: /Place hold/ }).click();
      await page.getByLabel("Reason").fill("legal-review");
      await page.getByRole("button", { name: "Place hold", exact: true }).click();
      const release = page.getByRole("button", { name: /^Release hold / });
      await expect(release).toBeVisible();
      return release;
    }
  },
  {
    name: "Apply a snapshot retention plan",
    dialog: /^Delete 1 snapshot of production\/postgres-primary/,
    prepare: async (page) => {
      await open(page, "/sets/" + SET + "/snapshot-retention");
      return page.getByRole("button", { name: /^Apply plan/ });
    }
  },
  {
    name: "Run a full maintenance window",
    dialog: "Run a full maintenance window on primary-nas",
    prepare: async (page) => {
      await open(page, "/repositories/maintenance");
      return page
        .locator("section.card")
        .filter({ has: page.getByRole("heading", { name: "primary-nas", exact: true }) })
        .getByRole("button", { name: /^Run full now/ });
    }
  }
];

for (const c of cases) {
  test.describe("#1765 " + c.name, () => {
    test("Cancel gives focus back to the control that opened it", async ({ page }) => {
      const opener = await c.prepare(page);
      await opener.click();
      const dlg = page.getByRole("dialog", { name: c.dialog });
      await expect(dlg).toBeVisible();
      await page.mouse.move(1, 1);
      await dlg.locator(".card__footer").getByRole("button").first().click();
      await expect(dlg).toBeHidden();
      await expect(opener).toBeFocused();
    });

    test("Escape gives focus back to the control that opened it", async ({ page }) => {
      test.skip(c.closesOnEscape === false, "this dialog has no Escape handler");
      const opener = await c.prepare(page);
      await opener.click();
      const dlg = page.getByRole("dialog", { name: c.dialog });
      await expect(dlg).toBeVisible();
      await page.mouse.move(1, 1);
      expect(await page.locator(".tooltip__pop:not([hidden])").count(), "a pop-up is still up when Escape is pressed, and it takes that Escape").toBe(0);
      await page.keyboard.press("Escape");
      await expect(dlg).toBeHidden();
      await expect(opener).toBeFocused();
    });
  });
}

test.describe("#1765 a click on the scrim", () => {
  for (const c of cases.filter((k) => /^(Supersede a key|Forget a kept reference|Retire a key)$/.test(k.name))) {
    test(c.name + ": the scrim gives focus back to the opener", async ({ page }) => {
      const opener = await c.prepare(page);
      await opener.click();
      const dlg = page.getByRole("dialog", { name: c.dialog });
      await expect(dlg).toBeVisible();
      await page.locator(".dialog-scrim").click({ position: { x: 4, y: 4 } });
      await expect(dlg).toBeHidden();
      await expect(opener).toBeFocused();
    });
  }
});
