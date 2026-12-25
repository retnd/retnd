import { readFileSync, mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { loadPlaywright } from "../../../docs/site/tools/harness.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(HERE, "../../..");

const args = process.argv.slice(2);
const outIndex = args.indexOf("--out");
const outDir = outIndex >= 0 ? resolve(args.splice(outIndex, 2)[1]) : null;
const base = (args[0] ?? "http://127.0.0.1:8765").replace(/\/$/, "");

const noControl = ["alerts.webhook.url_ref", "metrics.token"];

function fieldsInTheConfig() {
  const source = readFileSync(resolve(REPO, "core/internal/config/observability.go"), "utf8");
  const prefixes = {
    ObservabilityMetricsBlock: "metrics.",
    ObservabilityLogsBlock: "logs.",
    ObservabilityAlertsBlock: "alerts.",
    ObservabilityWebhook: "alerts.webhook."
  };
  const containers = ["ObservabilityMetricsBlock", "ObservabilityLogsBlock", "ObservabilityAlertsBlock", "ObservabilityWebhook"];
  const found = [];
  for (const [, name, body] of source.matchAll(/type (\w+) struct \{([\s\S]*?)\n\}/g)) {
    if (!(name in prefixes)) continue;
    for (const [, goType, key] of body.matchAll(/^\s+\w+\s+(\S+)\s+`yaml:"(\w+)/gm)) {
      if (containers.some((c) => goType.endsWith(c))) continue;
      found.push(prefixes[name] + key);
    }
  }
  return found.sort();
}

function fieldsInTheSheet() {
  const sheet = readFileSync(resolve(REPO, "docs/o18-walk.md"), "utf8");
  return [...sheet.matchAll(/^\| `((?:metrics|logs|alerts)\.[a-z_.]+)` \|/gm)].map((m) => m[1]).sort();
}

const failures = [];
const rows = [];
function row(field, ok, detail) {
  rows.push({ field, ok, detail });
  console.log((ok ? "ok    " : "FAIL  ") + field + (detail ? "  " + detail : ""));
  if (!ok) failures.push(field);
}

const fromConfig = fieldsInTheConfig();
const fromSheet = fieldsInTheSheet();
const missing = fromConfig.filter((f) => !fromSheet.includes(f));
const unknown = fromSheet.filter((f) => !fromConfig.includes(f));
row("the sheet names every field of the block", missing.length === 0 && unknown.length === 0, "config has " + fromConfig.length + ", sheet has " + fromSheet.length + (missing.length ? ", missing from the sheet: " + missing.join(", ") : "") + (unknown.length ? ", not in the config: " + unknown.join(", ") : ""));

const { chromium } = loadPlaywright();
const browser = await chromium.launch();
try {
  const context = await browser.newContext({ viewport: { width: 1280, height: 1500 }, locale: "en-GB", timezoneId: "Europe/Berlin" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(String(e)));
  await page.goto(base + "/settings");
  const card = page.locator("[data-observability]");
  await card.waitFor({ state: "visible", timeout: 30000 });
  await page.getByRole("button", { name: "Hide terminal" }).click().catch(() => {});
  await card.scrollIntoViewIfNeeded();
  if (outDir) mkdirSync(outDir, { recursive: true });

  const control = (label) => page.getByLabel(label, { exact: true });
  const shows = async (command) => {
    try {
      await card.getByText(command, { exact: false }).first().waitFor({ state: "visible", timeout: 5000 });
      return true;
    } catch {
      return false;
    }
  };
  const shot = async (name) => {
    if (outDir) await card.screenshot({ path: resolve(outDir, name + ".png") });
  };
  const step = async (field, action, command, after) => {
    try {
      await action();
      const echoed = await shows(command);
      const extra = after ? await after() : true;
      await shot(field.replace(/[^a-z0-9]+/g, "-"));
      row(field, echoed && extra, echoed ? "" : "no line reading: " + command);
    } catch (e) {
      row(field, false, String(e.message ?? e).split("\n")[0]);
    }
  };

  const enabled = page.getByRole("checkbox", { name: "Serve the scrape endpoint" });
  await step("metrics.enabled", () => enabled.check(), "retnd settings observability patch --metrics-enabled=false", () => enabled.isChecked());

  await step(
    "metrics.min_rebuild_interval",
    async () => {
      await control("Report cache (seconds)").fill("30");
    },
    "retnd settings observability patch --metrics-min-rebuild-interval 30s",
    async () => {
      await card.getByRole("button", { name: "Save", exact: true }).click();
      await page.waitForTimeout(600);
      return (await control("Report cache (seconds)").inputValue()) === "30" && (await card.getByRole("button", { name: "Save", exact: true }).isDisabled());
    }
  );

  await step(
    "the scrape token mint",
    () => card.getByRole("button", { name: "Mint scrape token" }).click(),
    "retnd settings observability rotate-scrape-token",
    async () => {
      const token = await page.getByLabel("Your scrape token").inputValue();
      await page.getByRole("button", { name: "I have stored it" }).click();
      const state = await card.getByTestId("scrape-token-state").innerText();
      return token.startsWith("rsc_") && /minted/.test(state);
    }
  );

  await step("logs.level", () => control("Log level").selectOption("debug"), "retnd settings observability patch --logs-level debug", () => card.getByTestId("logs-level-in-force").getByText("debug").first().isVisible());

  await step("alerts.delivery", () => control("Alert delivery").selectOption("webhook"), "retnd settings observability patch --alerts-delivery webhook", async () => (await control("Webhook format").isVisible()) && (await control("Plain http").isVisible()));

  await step("alerts.webhook.dialect", () => control("Webhook format").selectOption("alertmanager"), "retnd settings observability patch --webhook-dialect alertmanager", async () => (await control("Refresh every (seconds)").isVisible()) && (await control("Expire after (seconds)").isVisible()));

  await step("alerts.webhook.allow_insecure_http", () => control("Plain http").selectOption("allow"), "retnd settings observability patch --webhook-allow-insecure-http=true");

  await step(
    "alerts.webhook.refresh_interval",
    async () => {
      await control("Refresh every (seconds)").fill("120");
      await control("Refresh every (seconds)").blur();
    },
    "retnd settings observability patch --webhook-refresh-interval 2m"
  );

  await step(
    "alerts.webhook.resolve_ttl",
    async () => {
      await control("Expire after (seconds)").fill("900");
      await control("Expire after (seconds)").blur();
    },
    "retnd settings observability patch --webhook-resolve-ttl 15m"
  );

  const urlState = await card.getByTestId("alert-webhook-url-state").innerText();
  const textFields = await card.locator("input[type=text], input:not([type]), input[type=url], input[type=password], textarea").count();
  row("alerts.webhook.url_ref", /url_ref/.test(urlState) && textFields === 0, "no control, the card says where the reference lives");
  const tokenInputs = await card.getByLabel(/token/i).count();
  row("metrics.token", tokenInputs === 0, "no field to paste a token into");

  row("no page error while walking", problems.length === 0, problems.join(" | "));
  const walked = rows.map((r) => r.field);
  const unwalked = fromConfig.filter((f) => !noControl.includes(f) && !walked.includes(f));
  row("every field of the block was walked or is a recorded no-control decision", unwalked.length === 0, unwalked.join(", "));
} finally {
  await browser.close();
}

console.log("\n" + (rows.length - failures.length) + " of " + rows.length + " rows ok" + (failures.length ? ", failing: " + failures.join(", ") : ""));
process.exit(failures.length ? 1 : 0);
