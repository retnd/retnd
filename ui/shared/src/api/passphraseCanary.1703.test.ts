import { afterEach, describe, expect, it, vi } from "vitest";
import { httpApi, rememberInsecureTransportRequired, setInsecureTransportConfirmer } from "./client";

const CANARY = "c4n4ry-p4ssphr4se-0f-32-r4nd0m-byt3s";
const PASSWORD = "correct-horse-battery";

function answer(body: unknown) {
  return vi.fn().mockResolvedValue({ ok: true, status: 200, headers: new Headers(), json: async () => body });
}

function sent(fetchMock: ReturnType<typeof vi.fn>) {
  return fetchMock.mock.calls.map(([url, init]) => ({ url: String(url), body: String((init as RequestInit | undefined)?.body ?? "") }));
}

describe("#1703 a generated passphrase never crosses the browser", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    setInsecureTransportConfirmer(null);
  });

  it("a create with Generate one for me sends generate_passphrase and no passphrase reference", async () => {
    const fetchMock = answer({ domain: "vault", may_share: false, state: "DEGRADED", passphrase_custody: "generated" });
    vi.stubGlobal("fetch", fetchMock);
    await httpApi.createRepositoryDomain({ domain: "vault", isolation: "isolated", generatePassphrase: true });
    const body = JSON.parse(sent(fetchMock)[0].body);
    expect(body.generate_passphrase).toBe(true);
    expect("passphrase" in body).toBe(false);
  });

  it("the export sends only the destination in its body, and keeps nothing a server wrongly answers", async () => {
    const fetchMock = answer({ domain: "vault", state: "exported", generated_at: "2026-12-18T00:00:00Z", exported_at: "2026-12-18T00:01:00Z", passphrase: CANARY, destination: "/config/exports/vault.passphrase" });
    vi.stubGlobal("fetch", fetchMock);
    rememberInsecureTransportRequired(false);
    const custody = await httpApi.exportRepositoryPassphrase("vault", "/config/exports/vault.passphrase", { stepUpPassword: PASSWORD });
    expect(JSON.parse(sent(fetchMock)[0].body)).toEqual({ destination: "/config/exports/vault.passphrase" });
    expect(sent(fetchMock)[0].body.includes(PASSWORD)).toBe(false);
    expect(sent(fetchMock)[0].url.includes(PASSWORD)).toBe(false);
    expect(JSON.stringify(custody).includes(CANARY)).toBe(false);
    expect(JSON.stringify(custody).includes("vault.passphrase")).toBe(false);
  });

  it("the confirm sends no body and keeps nothing a server wrongly answers", async () => {
    const fetchMock = answer({ domain: "vault", state: "confirmed", generated_at: "2026-12-18T00:00:00Z", confirmed_at: "2026-12-18T00:02:00Z", passphrase: CANARY });
    vi.stubGlobal("fetch", fetchMock);
    const custody = await httpApi.confirmRepositoryPassphraseExport("vault");
    expect(sent(fetchMock)[0].body).toBe("");
    expect(JSON.stringify(custody).includes(CANARY)).toBe(false);
  });
});
