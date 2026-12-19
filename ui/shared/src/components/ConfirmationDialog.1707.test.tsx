import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";

afterEach(cleanup);

describe("#1707 two confirmation dialogs open at once", () => {
  it("each is named by its own title, so the question on top is not announced as the dialog under it", () => {
    render(
      <>
        <ConfirmationDialog open title="Export the passphrase of vault" confirmLabel="Export" onConfirm={() => undefined} onCancel={() => undefined}>
          <p>the first</p>
        </ConfirmationDialog>
        <ConfirmationDialog open title="This connection is not encrypted" confirmLabel="Continue anyway" onConfirm={() => undefined} onCancel={() => undefined}>
          <p>the second</p>
        </ConfirmationDialog>
      </>
    );
    expect(screen.getByRole("dialog", { name: "Export the passphrase of vault" })).toHaveTextContent("the first");
    expect(screen.getByRole("dialog", { name: "This connection is not encrypted" })).toHaveTextContent("the second");
  });

  it("no two titles share an id", () => {
    render(
      <>
        <ConfirmationDialog open title="One" confirmLabel="Go" onConfirm={() => undefined} onCancel={() => undefined}>
          <p>a</p>
        </ConfirmationDialog>
        <ConfirmationDialog open title="Two" confirmLabel="Go" onConfirm={() => undefined} onCancel={() => undefined}>
          <p>b</p>
        </ConfirmationDialog>
      </>
    );
    const ids = screen.getAllByRole("heading", { level: 2 }).map((h) => h.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids.every((id) => id !== "")).toBe(true);
  });

  it("Escape answers only the dialog on top, so the one under it stays open", async () => {
    const under = vi.fn();
    const top = vi.fn();
    render(
      <>
        <ConfirmationDialog open title="Export the passphrase of vault" confirmLabel="Export" onConfirm={() => undefined} onCancel={under}>
          <p>the first</p>
        </ConfirmationDialog>
        <ConfirmationDialog open title="This connection is not encrypted" confirmLabel="Continue anyway" onConfirm={() => undefined} onCancel={top}>
          <p>the second</p>
        </ConfirmationDialog>
      </>
    );
    await userEvent.keyboard("{Escape}");
    expect(top).toHaveBeenCalledTimes(1);
    expect(under).not.toHaveBeenCalled();
  });

  it("control: Escape still cancels a dialog that is open on its own", async () => {
    const only = vi.fn();
    render(
      <ConfirmationDialog open title="One" confirmLabel="Go" onConfirm={() => undefined} onCancel={only}>
        <p>a</p>
      </ConfirmationDialog>
    );
    await userEvent.keyboard("{Escape}");
    expect(only).toHaveBeenCalledTimes(1);
  });
});
