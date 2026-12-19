import { afterEach, describe, expect, it, vi } from "vitest";
import { httpApi } from "./client";

const WIRE_SET = {
  backup_set_id: "src/set-1",
  mode: "required",
  effective_mode: "required",
  is_override: true,
  key_provider: { kind: "external", source: "file: /etc/retnd/keys/new.txt" },
  effective_key_provider: { kind: "external", source: "file: /etc/retnd/keys/new.txt" }
};

function sent() {
  const fetchMock = vi.fn(async (_url: string, _init?: { body?: string }) => ({
    ok: true,
    status: 200,
    headers: { get: () => null },
    json: async () => WIRE_SET
  }));
  vi.stubGlobal("fetch", fetchMock);
  return () => JSON.parse(fetchMock.mock.calls[0][1]?.body ?? "{}") as Record<string, unknown>;
}

afterEach(() => vi.unstubAllGlobals());

describe("a set's key reference on the wire (#1516)", () => {
  it("sends keep_previous when the replaced reference is kept", async () => {
    const body = sent();
    await httpApi.setBackupSetEncryption("src", "set-1", {
      mode: "required",
      keyProvider: { external: { file: "/etc/retnd/keys/new.txt" } },
      keepPrevious: true
    });
    expect(body()).toEqual({ mode: "required", key_provider: { external: { file: "/etc/retnd/keys/new.txt" } }, keep_previous: true });
  });

  it("leaves keep_previous out when it is not asked for", async () => {
    const body = sent();
    await httpApi.setBackupSetEncryption("src", "set-1", { mode: "required", keyProvider: { external: { file: "/etc/retnd/keys/new.txt" } } });
    expect(body()).not.toHaveProperty("keep_previous");
    await httpApi.setBackupSetEncryption("src", "set-1", { mode: "off", keepPrevious: false });
    expect(JSON.parse(vi.mocked(fetch).mock.calls[1][1]?.body as string)).toEqual({ mode: "off" });
  });
});
