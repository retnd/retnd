import { describe, expect, it } from "vitest";
import type { SetActivityEvent } from "@shared/types/activity";
import { encryptionEventText, isEncryptionEvent } from "./feedText";

const ev = (event: string, result: SetActivityEvent["result"]): SetActivityEvent => ({
  sequence: 1, at: "2026-12-18T02:00:00Z", level: "info", event, scope: "set", message: event, result, fields: { key_id: "x3f00aa11bb22cc33" }
});

describe("an external key can be superseded and retired (#1514)", () => {
  it("words key_superseded on success and on refusal", () => {
    expect(isEncryptionEvent("key_superseded")).toBe(true);
    expect(encryptionEventText(ev("key_superseded", "success"))).toBe("external key x3f00aa11bb22cc33 superseded: nothing new is written under it");
    expect(encryptionEventText(ev("key_superseded", "error"))).toContain("external key x3f00aa11bb22cc33 was not superseded");
  });

  it("says key retired without calling every key managed", () => {
    const retired = encryptionEventText(ev("key_retired", "success")) as string;
    expect(retired).toBe("key retired: x3f00aa11bb22cc33");
    expect(encryptionEventText(ev("key_retired", "error"))).not.toContain("managed");
  });
});
