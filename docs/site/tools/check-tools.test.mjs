// Red-first tests for the capture-tooling gate (#926). Run with:
//
//     node --test docs/site/tools/check-tools.test.mjs
//
// Each test plants one of the breaks the issue names (or the stale step
// names of #788) and asserts the gate notices it, then asserts the tree as
// it stands passes. No browser and no dev server: the gate has to be cheap
// enough for every PR that touches ui/shared or docs/site/tools.
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";

import { captureLabels, encodeProbe, examplePortAccepted, loadUiSource, staleLabels } from "./check-tools.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const HARNESS = resolve(HERE, "harness.mjs");
const SCREENS = resolve(HERE, "../screens");

/** A copy of the harness with one edit, loadable on its own because it only
 *  imports node builtins. */
function mutatedHarness(from, to) {
  const src = readFileSync(HARNESS, "utf8");
  assert.ok(src.includes(from), "the harness no longer contains " + JSON.stringify(from) + ", fix this test's anchor");
  const dir = mkdtempSync(join(tmpdir(), "926-harness-"));
  const file = join(dir, "harness.mjs");
  writeFileSync(file, src.replace(from, to));
  return pathToFileURL(file).href;
}

test("a clip encodes with the harness as it stands", async () => {
  await encodeProbe(pathToFileURL(HARNESS).href);
});

test("an unbound FFMPEG in Clip.write is caught (break 1 of #926)", async () => {
  const url = mutatedHarness("const bin = ffmpeg();", "const bin = FFMPEG;");
  await assert.rejects(encodeProbe(url), /FFMPEG is not defined/);
});

test("EXAMPLE.port is a port the wizard accepts", async () => {
  assert.equal(await examplePortAccepted(pathToFileURL(HARNESS).href), true);
});

test("the placeholder port <your-ssh-port> is caught (break 2 of #926)", async () => {
  const url = mutatedHarness('port: "22"', 'port: "<your-ssh-port>"');
  assert.equal(await examplePortAccepted(url), false);
});

test("a label for a step the UI no longer has is reported (#788)", () => {
  const ui = 'const steps = ["Source", "Connection test", "Review"];';
  const script = 'await railStep("Credentials").click();\nawait page.getByRole("button", { name: "Review" }).click();';
  assert.deepEqual(staleLabels(script, ui), ["Credentials"]);
});

test("literal regex labels are checked, computed ones are not", () => {
  assert.deepEqual(captureLabels('getByLabel(/Private key/) getByText(/^Password/) getByText(/SHA256:/) getByText(/a.*b/)').sort(), [
    "Password",
    "Private key",
    "SHA256:"
  ]);
});

test("every label a capture script drives still exists in the shipped UI", () => {
  const ui = loadUiSource();
  const bad = {};
  for (const f of readdirSync(HERE).filter((n) => /^capture-.*\.mjs$/.test(n))) {
    const stale = staleLabels(readFileSync(join(HERE, f), "utf8"), ui);
    if (stale.length) bad[f] = stale;
  }
  assert.deepEqual(bad, {});
});

test("the Observability card has a capture step, a committed clip and a place on the web UI page (#1615)", () => {
  const script = readFileSync(join(HERE, "capture-web-ui.mjs"), "utf8");
  assert.match(script, /new Clip\(page, "ui-observability"/);
  assert.ok(existsSync(resolve(HERE, "../screens/ui-observability.gif")), "docs/site/screens/ui-observability.gif is not committed");
  const page = readFileSync(resolve(HERE, "../web-ui.html"), "utf8");
  assert.ok(page.includes('src="screens/ui-observability.gif"'), "docs/site/web-ui.html does not embed the clip");
});

test("a window that ends above the bottom of the card is reported as clipped (#1707)", async () => {
  const { clippedBy } = await import(pathToFileURL(HARNESS).href);
  assert.equal(typeof clippedBy, "function", "harness.mjs exports no clippedBy");
  assert.equal(clippedBy({ y: 0, height: 2600 }, 2400, 0), 200);
  assert.equal(clippedBy({ y: 100, height: 2000 }, 2400, 16), 0);
  assert.equal(clippedBy({ y: 100, height: 2300 }, 2400, 16), 16);
});

test("capture-encryption.mjs refuses a picture its window clips (#1707)", () => {
  const script = readFileSync(join(HERE, "capture-encryption.mjs"), "utf8");
  assert.match(script, /clippedBy\(/);
});

test("no committed encryption or recovery picture is as tall as the window it was shot in (#1707)", () => {
  const SCALE = 2;
  const declared = (script, name) => Number(new RegExp("^const " + name + " = (\\d+);", "m").exec(readFileSync(join(HERE, script), "utf8"))?.[1]);
  const windows = [
    ["encryption-", "capture-encryption.mjs"],
    ["recovery-", "capture-recovery-assurance.mjs"]
  ];
  const clipped = [];
  for (const [prefix, script] of windows) {
    const tall = declared(script, "TALL");
    assert.ok(tall > 0, script + " no longer declares const TALL = <number>, fix this test's anchor");
    const narrowTall = declared(script, "NARROW_TALL") || tall;
    for (const name of readdirSync(SCREENS).filter((n) => n.startsWith(prefix) && n.endsWith(".png"))) {
      const window = (name.includes("-narrow") ? narrowTall : tall) * SCALE;
      const height = readFileSync(join(SCREENS, name)).readUInt32BE(20);
      if (height >= window) clipped.push(name + " is " + height + "px tall, the window is " + window + "px");
    }
  }
  assert.deepEqual(clipped, []);
});
