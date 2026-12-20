import { describe, expect, it } from "vitest";

import { createMockApi } from "@shared/api/mock";
import captureScript from "../../../../docs/site/tools/capture-encryption.mjs?raw";

describe("the re-encrypt by key capture step (#1707)", () => {
  it("picks a destination the dialog offers for that key", async () => {
    const step = captureScript.slice(captureScript.indexOf('"reencrypt-by-key": {'));
    const picked = /getByRole\("radio", \{ name: "([^"]+)" \}\)/.exec(step)?.[1];
    expect(picked, "the step names a destination radio").toBeDefined();

    const plan = await createMockApi("encryption-external-rotation").planReencrypt({ key: "mk-2026-09-03-a" });
    const offered = [...new Set(plan.copies.filter((c) => c.refusal === null && c.to !== null).map((c) => c.to))];

    expect(offered.length).toBeGreaterThan(0);
    expect(offered).toContain(picked);
  });
});
