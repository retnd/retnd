import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { useReturnFocus } from "./useReturnFocus";

afterEach(cleanup);

function Panel({ open, onClose }: { open: boolean; onClose(): void }) {
  useReturnFocus(open);
  return open ? <button onClick={onClose}>Close panel</button> : null;
}

function Page() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button onClick={() => setOpen(true)}>Open panel</button>
      <Panel open={open} onClose={() => setOpen(false)} />
    </>
  );
}

describe("#1765 useReturnFocus on a dialog that stays mounted and flips open", () => {
  it("gives focus back to the control that was focused when open turned true", async () => {
    render(<Page />);
    const opener = screen.getByRole("button", { name: "Open panel" });
    opener.focus();
    await userEvent.keyboard("{Enter}");
    await userEvent.click(screen.getByRole("button", { name: "Close panel" }));
    expect(opener).toHaveFocus();
  });

  it("follows the opener of each opening", async () => {
    function Two() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>First</button>
          <button onClick={() => setOpen(true)}>Second</button>
          <Panel open={open} onClose={() => setOpen(false)} />
        </>
      );
    }
    render(<Two />);
    const second = screen.getByRole("button", { name: "Second" });
    screen.getByRole("button", { name: "First" }).focus();
    await userEvent.keyboard("{Enter}");
    await userEvent.click(screen.getByRole("button", { name: "Close panel" }));
    second.focus();
    await userEvent.keyboard("{Enter}");
    await userEvent.click(screen.getByRole("button", { name: "Close panel" }));
    expect(second).toHaveFocus();
  });
});
