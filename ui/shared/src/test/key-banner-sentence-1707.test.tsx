import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";

import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import type { RetndApi } from "@shared/api/contracts";
import { EncryptionCard } from "@shared/encryption/EncryptionCard";
import { EncryptionHealthRows } from "@shared/encryption/EncryptionHealthRows";
import { resetGraphForTests } from "@shared/state/graph";

const REFUSAL = "Copies that need it are refused rather than written in plaintext";
const UNREACHABLE_KEY = "mk-2026-05-05-a";

beforeEach(() => {
  window.localStorage.clear();
  resetGraphForTests();
});
afterEach(() => {
  cleanup();
  resetGraphForTests();
});

async function apiWhoseReasonIs(reason: string | null): Promise<RetndApi> {
  const api = createMockApi("encryption-external-rotation");
  const keys = await api.listEncryptionKeys!();
  api.listEncryptionKeys = async () => keys.map((k) => (k.id === UNREACHABLE_KEY ? { ...k, reason } : k));
  return api;
}

function renderWith(api: RetndApi, ui: React.ReactNode) {
  return render(
    <MemoryRouter>
      <ApiProvider api={api}>{ui}</ApiProvider>
    </MemoryRouter>
  );
}

async function bannerText(): Promise<string> {
  const body = await screen.findByText(new RegExp(REFUSAL));
  return body.textContent ?? "";
}

describe("the key banner sentence (#1707)", () => {
  it("ends the reason with a full stop before the refusal, on the Settings card", async () => {
    renderWith(await apiWhoseReasonIs("the key file is missing from this host"), <EncryptionCard readOnly={false} />);
    expect(await bannerText()).toBe(
      "the key file is missing from this host. " + REFUSAL + ", and nothing was deleted."
    );
  });

  it("does not double a full stop the reason already carries, on the Settings card", async () => {
    renderWith(await apiWhoseReasonIs("the key file is missing from this host."), <EncryptionCard readOnly={false} />);
    expect(await bannerText()).toBe(
      "the key file is missing from this host. " + REFUSAL + ", and nothing was deleted."
    );
  });

  it("keeps its own sentence when the reason is empty, on the Settings card", async () => {
    renderWith(await apiWhoseReasonIs(null), <EncryptionCard readOnly={false} />);
    expect(await bannerText()).toBe("The key does not resolve right now. " + REFUSAL + ", and nothing was deleted.");
  });

  it("does not double a full stop the reason already carries, on the Dashboard row", async () => {
    renderWith(await apiWhoseReasonIs("the key file is missing from this host."), <EncryptionHealthRows />);
    const body = await screen.findByText(new RegExp(REFUSAL));
    expect(body.textContent).toBe(
      "Key " + UNREACHABLE_KEY + ": the key file is missing from this host. " + REFUSAL + ". Nothing was deleted."
    );
  });
});
