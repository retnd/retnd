import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import type { RetndApi } from "@shared/api/contracts";
import { createMockApi } from "@shared/api/mock";
import type { Scenario } from "@shared/api/mock";
import { forgetInsecureTransportConsent, setInsecureTransportConfirmer } from "@shared/api/client";
import { PassphraseDialog } from "@shared/pages/PassphraseDialog";
import { resetGraphForTests } from "@shared/state/graph";

const DESTINATION = "/config/exports/home.passphrase";
const PASSWORD = "correct-horse-battery";

beforeEach(() => resetGraphForTests());
afterEach(() => {
  setInsecureTransportConfirmer(null);
  forgetInsecureTransportConsent();
  cleanup();
});

let made = 0;

async function open(scenario: Scenario, answer: boolean) {
  const base = createMockApi(scenario);
  const domain = "vault-" + ++made;
  await base.createRepositoryDomain({ domain, isolation: "isolated", generatePassphrase: true });
  const events: string[] = [];
  const exportRepositoryPassphrase = vi.fn(async (...args: Parameters<RetndApi["exportRepositoryPassphrase"]>) => {
    events.push("export");
    return base.exportRepositoryPassphrase(...args);
  });
  const api = { ...base, exportRepositoryPassphrase } as unknown as RetndApi;
  const asked = vi.fn(async () => {
    events.push("asked");
    return answer;
  });
  setInsecureTransportConfirmer(asked);
  render(
    <ApiProvider api={api}>
      <PassphraseDialog domain={domain} mode="export" onClose={() => undefined} onChanged={() => undefined} />
    </ApiProvider>
  );
  return { events, asked, exportRepositoryPassphrase };
}

async function pressExport() {
  await userEvent.type(await screen.findByLabelText("Write the file to"), DESTINATION);
  await userEvent.type(await screen.findByLabelText("Your password"), PASSWORD);
  const go = screen.getByRole("button", { name: "Export" }) as HTMLButtonElement;
  await waitFor(() => expect(go.disabled).toBe(false));
  await userEvent.click(go);
}

describe("#1707 exporting a passphrase over a connection that is not encrypted", () => {
  it("asks before the password is sent, and exports after a yes", async () => {
    const { events, asked, exportRepositoryPassphrase } = await open("insecure-transport", true);
    await pressExport();
    await screen.findByTestId("export-step");
    expect(asked).toHaveBeenCalledTimes(1);
    expect(exportRepositoryPassphrase).toHaveBeenCalledTimes(1);
    expect(events).toEqual(["asked", "export"]);
  });

  it("sends nothing after a no, and says so, with the dialog still open on step 1", async () => {
    const { asked, exportRepositoryPassphrase } = await open("insecure-transport", false);
    await pressExport();
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(1));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Nothing was sent/);
    expect(exportRepositoryPassphrase).not.toHaveBeenCalled();
    expect(screen.queryByTestId("export-step")).toBeNull();
    expect(screen.getByRole("button", { name: "Export" })).toBeInTheDocument();
  });

  it("does not ask again once the operator has said continue earlier in the page", async () => {
    const { asked, exportRepositoryPassphrase } = await open("insecure-transport", true);
    const { acknowledgeInsecureTransport } = await import("@shared/api/client");
    await acknowledgeInsecureTransport();
    asked.mockClear();
    await pressExport();
    await screen.findByTestId("export-step");
    expect(asked).not.toHaveBeenCalled();
    expect(exportRepositoryPassphrase).toHaveBeenCalledTimes(1);
  });

  it("control: an encrypted connection is never asked", async () => {
    const { asked, exportRepositoryPassphrase } = await open("local-account-profile", true);
    await pressExport();
    await screen.findByTestId("export-step");
    expect(asked).not.toHaveBeenCalled();
    expect(exportRepositoryPassphrase).toHaveBeenCalledTimes(1);
  });
});
