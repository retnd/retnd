import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import "@shared/design-system/components.css";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import { resetGraphForTests } from "@shared/state/graph";
import { setTooltipsEnabled } from "@shared/state/tooltipNodes";

beforeEach(() => {
  resetGraphForTests();
  setTooltipsEnabled(true);
});
afterEach(cleanup);

const popupOpen = () => document.querySelector(".tooltip__pop:not([hidden])") !== null;

function Host({ tooltip = false, afterClose }: { tooltip?: boolean; afterClose?: () => void }) {
  const [open, setOpen] = useState(false);
  const close = () => {
    setOpen(false);
    afterClose?.();
  };
  const opener = <button onClick={() => setOpen(true)}>Open it</button>;
  return (
    <>
      <button>Before</button>
      {tooltip ? <InfoTooltip id="shell.sign-out">{opener}</InfoTooltip> : opener}
      <button>After</button>
      <ConfirmationDialog open={open} title="Remove it" confirmLabel="Remove" onConfirm={close} onCancel={close}>
        <p>sure?</p>
      </ConfirmationDialog>
    </>
  );
}

async function openFromKeyboard() {
  const opener = screen.getByRole("button", { name: "Open it" });
  opener.focus();
  await userEvent.keyboard("{Enter}");
  expect(screen.getByRole("dialog", { name: "Remove it" })).toBeInTheDocument();
  return opener;
}

describe("#1765 a confirmation dialog gives focus back to what opened it", () => {
  it("Cancel", async () => {
    render(<Host />);
    const opener = await openFromKeyboard();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(opener).toHaveFocus();
  });

  it("the confirm button", async () => {
    render(<Host />);
    const opener = await openFromKeyboard();
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(opener).toHaveFocus();
  });

  it("Escape", async () => {
    render(<Host />);
    const opener = await openFromKeyboard();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(opener).toHaveFocus();
  });

  it("a click on the scrim", async () => {
    const { container } = render(<Host />);
    const opener = await openFromKeyboard();
    await userEvent.click(container.ownerDocument.querySelector(".dialog-scrim") as HTMLElement);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(opener).toHaveFocus();
  });

  it("so Tab carries on from the opener", async () => {
    render(<Host />);
    await openFromKeyboard();
    await userEvent.keyboard("{Escape}");
    await userEvent.tab();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
  });

  it("when the opener sits in a tooltip, restoring focus does not open the tooltip", async () => {
    render(<Host tooltip />);
    expect(popupOpen()).toBe(false);
    const opener = await openFromKeyboard();
    expect(popupOpen()).toBe(false);
    await userEvent.keyboard("{Escape}");
    expect(opener).toHaveFocus();
    expect(popupOpen()).toBe(false);
  });

  it("control: the same tooltip still opens when a person tabs onto its control", async () => {
    render(<Host tooltip />);
    await userEvent.tab();
    await userEvent.tab();
    expect(screen.getByRole("button", { name: "Open it" })).toHaveFocus();
    expect(popupOpen()).toBe(true);
  });

  it("an opener that is gone by then is left alone, and nothing throws", async () => {
    function Vanishing() {
      const [open, setOpen] = useState(false);
      const [shown, setShown] = useState(true);
      return (
        <>
          {shown ? <button onClick={() => setOpen(true)}>Open it</button> : null}
          <ConfirmationDialog open={open} title="Remove it" confirmLabel="Remove" onConfirm={() => { setShown(false); setOpen(false); }} onCancel={() => setOpen(false)}>
            <p>sure?</p>
          </ConfirmationDialog>
        </>
      );
    }
    render(<Vanishing />);
    screen.getByRole("button", { name: "Open it" }).focus();
    await userEvent.keyboard("{Enter}");
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.body).toHaveFocus();
  });

  it("focus the caller moved on purpose is not taken back", async () => {
    function Steers() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>Open it</button>
          <input aria-label="elsewhere" />
          <ConfirmationDialog
            open={open}
            title="Remove it"
            confirmLabel="Remove"
            onConfirm={() => {
              setOpen(false);
              (document.querySelector("input") as HTMLInputElement).focus();
            }}
            onCancel={() => setOpen(false)}
          >
            <p>sure?</p>
          </ConfirmationDialog>
        </>
      );
    }
    render(<Steers />);
    screen.getByRole("button", { name: "Open it" }).focus();
    await userEvent.keyboard("{Enter}");
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.getByLabelText("elsewhere")).toHaveFocus();
  });

  it("opening it a second time returns to the second opener", async () => {
    render(<Host />);
    await openFromKeyboard();
    await userEvent.keyboard("{Escape}");
    const opener = await openFromKeyboard();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(opener).toHaveFocus();
  });
});
