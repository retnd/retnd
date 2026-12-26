import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, setTheme } from "./helpers";

const S = "assurance-default-untested";
const STORAGE_KEY = "retnd.nav.width";

const tree = (page: Page) => page.getByRole("tree", { name: "Settings panels" });
const item = (page: Page, name: string) => tree(page).getByRole("treeitem", { name });
const handle = (page: Page) => page.getByRole("separator", { name: "Resize side panel" });
const width = async (page: Page) => (await page.locator("nav[aria-label=Sections]").boundingBox())!.width;

async function openSettings(page: Page) {
  await open(page, "/settings", S, { wire: true });
  await expect(tree(page)).toBeVisible();
  await expect(page.locator("#system-information")).toHaveCount(1);
}

async function layoutSettled(page: Page) {
  await page.evaluate(
    () =>
      new Promise<void>((resolve, reject) => {
        const started = performance.now();
        let last = -1;
        let steady = 0;
        const tick = () => {
          const height = document.documentElement.scrollHeight;
          steady = height === last ? steady + 1 : 0;
          last = height;
          if (steady >= 30) return resolve();
          if (performance.now() - started > 10_000) return reject(new Error("the page kept growing for 10 s"));
          requestAnimationFrame(tick);
        };
        tick();
      })
  );
}

test.describe("#1820 the tree lists every panel without a second list", () => {
  test("#1820 one treeitem per anchored panel, in page order, and only on Settings", async ({ page }) => {
    await openSettings(page);
    const ids = await page.locator("[data-settings-section]").evaluateAll((els) => els.map((e) => e.id));
    expect(ids.length).toBeGreaterThan(10);
    const hrefs = await tree(page).getByRole("treeitem").evaluateAll((els) => els.map((e) => (e.getAttribute("href") ?? "").split("#")[1]));
    expect(hrefs).toEqual(ids);
    await open(page, "/backups", S, { wire: true });
    await expect(page.getByRole("tree", { name: "Settings panels" })).toHaveCount(0);
  });

  test("#1820 a panel added to the page shows up in the tree", async ({ page }) => {
    await openSettings(page);
    await page.evaluate(() => {
      const el = document.createElement("section");
      el.id = "late-panel";
      el.setAttribute("data-settings-section", "");
      el.innerHTML = "<h2>Late panel</h2>";
      document.querySelector("[data-settings-page]")!.appendChild(el);
    });
    await expect(item(page, "Late panel")).toBeVisible();
  });

  test("#1820 the tree is a tree and the Settings link stays a link", async ({ page }) => {
    await openSettings(page);
    await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Settings" })).toBeVisible();
    await expect(item(page, "System information")).toHaveAttribute("aria-level", "1");
  });
});

test.describe("#1820 jumping to a panel", () => {
  test("#1820 clicking an entry scrolls to the panel, sets the hash and moves focus to it", async ({ page }) => {
    await openSettings(page);
    await item(page, "System information").click();
    await expect(page).toHaveURL(/\/settings(\?[^#]*)?#system-information$/);
    await expect(page.locator("#system-information").getByRole("heading", { name: "System information" })).toBeInViewport({ ratio: 1 });
    await expect(page.locator("#system-information")).toBeFocused();
  });

  test("#1820 the entry for the panel in view is current as the page scrolls, and the hash follows", async ({ page }) => {
    await openSettings(page);
    await expect(tree(page).getByRole("treeitem").first()).toHaveAttribute("aria-current", "location");
    await layoutSettled(page);
    await page.locator("#system-information").evaluate((el) => el.scrollIntoView({ block: "start", behavior: "instant" }));
    await expect(item(page, "System information")).toHaveAttribute("aria-current", "location");
    await expect(tree(page).locator("[aria-current=location]")).toHaveCount(1);
    await expect.poll(() => page.evaluate(() => location.hash)).toBe("#system-information");
  });

  test("#1820 opening /settings#platform marks that entry current", async ({ page }) => {
    await open(page, "/settings", S, { wire: true });
    await page.goto("/settings?scenario=" + S + "&wire=1#platform");
    await expect(item(page, "Platform")).toHaveAttribute("aria-current", "location");
  });
});

test.describe("#1820 the side panel scrolls on its own and stays put", () => {
  test("#1820 the page scrolls and the panel stays at the top of the window", async ({ page }) => {
    await openSettings(page);
    const before = (await page.locator("nav[aria-label=Sections]").boundingBox())!;
    await page.evaluate(() => window.scrollTo({ top: 1200, behavior: "instant" }));
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(400);
    const after = (await page.locator("nav[aria-label=Sections]").boundingBox())!;
    expect(before.y).toBeGreaterThan(0);
    expect(after.y).toBe(0);
  });

  test("#1820 in a short window the panel scrolls without moving the page, and every entry can be reached", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 700 });
    await openSettings(page);
    const nav = page.locator("nav[aria-label=Sections]");
    const metrics = await nav.evaluate((el) => ({ scroll: el.scrollHeight, client: el.clientHeight, overflow: getComputedStyle(el).overflowY }));
    expect(metrics.overflow).toBe("auto");
    expect(metrics.scroll).toBeGreaterThan(metrics.client);
    const pageY = await page.evaluate(() => window.scrollY);
    await nav.hover();
    await page.mouse.wheel(0, 3000);
    await expect.poll(() => nav.evaluate((el) => el.scrollTop)).toBeGreaterThan(100);
    expect(await page.evaluate(() => window.scrollY)).toBe(pageY);
    const last = tree(page).getByRole("treeitem").last();
    await expect(last).toBeInViewport();
    const box = (await last.boundingBox())!;
    const navBox = (await nav.boundingBox())!;
    expect(box.y + box.height).toBeLessThanOrEqual(navBox.y + navBox.height);
  });
});

test.describe("#1820 the resizable side panel", () => {
  test("#1820 the handle is a focusable separator with its value, min and max", async ({ page }) => {
    await openSettings(page);
    const h = handle(page);
    await expect(h).toHaveAttribute("aria-orientation", "vertical");
    await expect(h).toHaveAttribute("tabindex", "0");
    const [now, min, max] = await Promise.all(["aria-valuenow", "aria-valuemin", "aria-valuemax"].map((a) => h.getAttribute(a).then(Number)));
    expect(min).toBeLessThan(now);
    expect(max).toBeGreaterThan(now);
    expect(Math.round(await width(page))).toBe(now);
  });

  test("#1820 dragging the right border changes the width, within the limits, and it is remembered", async ({ page }) => {
    await openSettings(page);
    const start = await width(page);
    const box = (await handle(page).boundingBox())!;
    const y = box.y + 200;
    const x = box.x + box.width / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 90, y, { steps: 6 });
    await page.mouse.up();
    expect(Math.round(await width(page))).toBe(Math.round(start + 90));
    await expect(handle(page)).toHaveAttribute("aria-valuenow", String(Math.round(start + 90)));
    await page.reload();
    await expect(tree(page)).toBeVisible();
    expect(Math.round(await width(page))).toBe(Math.round(start + 90));
    const max = Number(await handle(page).getAttribute("aria-valuemax"));
    const min = Number(await handle(page).getAttribute("aria-valuemin"));
    const b2 = (await handle(page).boundingBox())!;
    await page.mouse.move(b2.x + 2, y);
    await page.mouse.down();
    await page.mouse.move(b2.x + 1000, y, { steps: 6 });
    await page.mouse.up();
    expect(Math.round(await width(page))).toBe(max);
    const b3 = (await handle(page).boundingBox())!;
    await page.mouse.move(b3.x + 2, y);
    await page.mouse.down();
    await page.mouse.move(0, y, { steps: 6 });
    await page.mouse.up();
    expect(Math.round(await width(page))).toBe(min);
  });

  test("#1820 the arrow keys, Home and End resize it from the keyboard", async ({ page }) => {
    await openSettings(page);
    const start = await width(page);
    await handle(page).focus();
    await page.keyboard.press("ArrowRight");
    expect(Math.round(await width(page))).toBeGreaterThan(Math.round(start));
    await page.keyboard.press("ArrowLeft");
    await page.keyboard.press("ArrowLeft");
    expect(Math.round(await width(page))).toBeLessThan(Math.round(start));
    await page.keyboard.press("End");
    expect(Math.round(await width(page))).toBe(Number(await handle(page).getAttribute("aria-valuemax")));
    await page.keyboard.press("Home");
    expect(Math.round(await width(page))).toBe(Number(await handle(page).getAttribute("aria-valuemin")));
  });

  test("#1820 a stored width outside the limits is clamped, and rubbish is ignored", async ({ page }) => {
    await page.addInitScript((k) => {
      if (sessionStorage.getItem("seeded")) return;
      sessionStorage.setItem("seeded", "1");
      localStorage.setItem(k, "9999");
    }, STORAGE_KEY);
    await openSettings(page);
    expect(Math.round(await width(page))).toBe(Number(await handle(page).getAttribute("aria-valuemax")));
    await page.evaluate((k) => localStorage.setItem(k, "wide"), STORAGE_KEY);
    await page.reload();
    await expect(tree(page)).toBeVisible();
    expect(Math.round(await width(page))).toBe(206);
  });

  test("#1820 a narrow panel truncates a long name and the full name stays available", async ({ page }) => {
    await openSettings(page);
    await page.evaluate(() => {
      const el = document.createElement("section");
      el.id = "long-panel";
      el.setAttribute("data-settings-section", "");
      el.innerHTML = "<h2>An exceedingly long panel name that cannot possibly fit</h2>";
      document.querySelector("[data-settings-page]")!.appendChild(el);
    });
    const long = item(page, "An exceedingly long panel name that cannot possibly fit");
    await expect(long).toHaveAttribute("title", "An exceedingly long panel name that cannot possibly fit");
    const clipped = await long.evaluate((el) => {
      const text = el.querySelector("[data-tree-label]") ?? el;
      return { overflow: getComputedStyle(text).textOverflow, scroll: text.scrollWidth, client: text.clientWidth };
    });
    expect(clipped.overflow).toBe("ellipsis");
    expect(clipped.scroll).toBeGreaterThan(clipped.client);
  });
});

test.describe("#1820 keyboard in the tree", () => {
  test("#1820 one tab stop, arrows move between entries, Home and End go to the ends, Enter jumps", async ({ page }) => {
    await openSettings(page);
    const items = tree(page).getByRole("treeitem");
    expect(await items.evaluateAll((els) => els.filter((e) => e.getAttribute("tabindex") === "0").length)).toBe(1);
    await items.first().focus();
    await page.keyboard.press("ArrowDown");
    await expect(items.nth(1)).toBeFocused();
    await page.keyboard.press("ArrowUp");
    await expect(items.first()).toBeFocused();
    await page.keyboard.press("End");
    await expect(items.last()).toBeFocused();
    await page.keyboard.press("Home");
    await expect(items.first()).toBeFocused();
    await item(page, "System information").focus();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/#system-information$/);
    await expect(page.locator("#system-information")).toBeFocused();
    await expect(page.locator("#system-information").getByRole("heading", { name: "System information" })).toBeInViewport({ ratio: 1 });
  });
});

test.describe("#1820 narrow and mobile layouts keep working", () => {
  for (const w of [360, 700]) {
    test(`#1820 at ${w}px the tree is reachable, jumping works and the page does not scroll sideways`, async ({ page }) => {
      await page.setViewportSize({ width: w, height: 800 });
      await openSettings(page);
      await expect(handle(page)).toBeHidden();
      await item(page, "System information").scrollIntoViewIfNeeded();
      await item(page, "System information").click();
      await expect(page.locator("#system-information").getByRole("heading", { name: "System information" })).toBeInViewport();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    });
  }
});

test.describe("#1820 contrast", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`#1820 the tree text, the current entry and the handle meet WCAG AA in the ${theme} theme`, async ({ page }) => {
      await openSettings(page);
      await setTheme(page, theme);
      await page.evaluate(() => (document.querySelector("[data-settings-section]") as HTMLElement).scrollIntoView());
      const m = await page.evaluate(() => {
        const c = document.createElement("canvas").getContext("2d")!;
        const rgb = (s: string) => { c.clearRect(0, 0, 1, 1); c.fillStyle = "#000"; c.fillStyle = s; c.fillRect(0, 0, 1, 1); return Array.from(c.getImageData(0, 0, 1, 1).data.slice(0, 3)); };
        const lum = ([r, g, b]: number[]) => { const f = (v: number) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b); };
        const ratio = (a: string, b: string) => { const x = lum(rgb(a)), y = lum(rgb(b)); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
        const bgOf = (el: Element) => { for (let n: Element | null = el; n; n = n.parentElement) { const v = getComputedStyle(n).backgroundColor; if (!/rgba\(0, 0, 0, 0\)|transparent/.test(v)) return v; } return "#fff"; };
        const items = Array.from(document.querySelectorAll('[role=tree] [role=treeitem]'));
        const plain = items.find((e) => e.getAttribute("aria-current") !== "location")!;
        const current = items.find((e) => e.getAttribute("aria-current") === "location")!;
        const sep = document.querySelector('[role=separator][aria-label="Resize side panel"]')!;
        const edge = getComputedStyle(sep, "::after").backgroundColor;
        const edgeSolid = /rgba\(0, 0, 0, 0\)|transparent/.test(edge) ? getComputedStyle(sep).backgroundColor : edge;
        return {
          plain: ratio(getComputedStyle(plain).color, bgOf(plain)),
          current: ratio(getComputedStyle(current).color, bgOf(current)),
          handle: ratio(edgeSolid, bgOf(sep.parentElement!))
        };
      });
      console.log(`CONTRAST #1820 ${theme} | entry ${m.plain.toFixed(2)}:1 | current entry ${m.current.toFixed(2)}:1 | handle ${m.handle.toFixed(2)}:1`);
      expect(m.plain).toBeGreaterThanOrEqual(4.5);
      expect(m.current).toBeGreaterThanOrEqual(4.5);
      expect(m.handle).toBeGreaterThanOrEqual(3);
    });
  }
});
