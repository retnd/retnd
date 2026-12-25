import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { SettingsTree } from "@shared/layouts/SettingsTree";
import { NavResizeHandle } from "@shared/layouts/NavResizeHandle";
import { NAV_WIDTH, clampNavWidth, readNavWidth, saveNavWidth } from "@shared/layouts/navWidth";

function Hash() {
  return <output data-testid="hash">{useLocation().hash}</output>;
}

function page(panels: Array<[string, string]>) {
  return (
    <div data-settings-page="">
      {panels.map(([id, title]) => (
        <section key={id} id={id} data-settings-section="">
          <h2>{title}<button type="button">i</button></h2>
        </section>
      ))}
    </div>
  );
}

function renderTree(panels: Array<[string, string]>) {
  return render(
    <MemoryRouter initialEntries={["/settings"]}>
      {page(panels)}
      <SettingsTree />
      <Hash />
    </MemoryRouter>
  );
}

const PANELS: Array<[string, string]> = [["alpha", "Alpha"], ["beta", "Beta"], ["gamma", "Gamma"]];

const scrolledTo: string[] = [];

beforeEach(() => {
  scrolledTo.length = 0;
  Element.prototype.scrollIntoView = vi.fn(function (this: Element) {
    scrolledTo.push(this.id);
  });
});

afterEach(() => {
  Reflect.deleteProperty(Element.prototype, "scrollIntoView");
  window.localStorage.clear();
});

describe("SettingsTree (#1820)", () => {
  it("lists every anchored panel from the page, named by its heading", () => {
    renderTree(PANELS);
    const tree = screen.getByRole("tree", { name: "Settings panels" });
    const items = screen.getAllByRole("treeitem");
    expect(items.map((e) => e.textContent)).toEqual(["Alpha", "Beta", "Gamma"]);
    expect(tree).toContainElement(items[0]);
    expect(items[0]).toHaveAttribute("title", "Alpha");
  });

  it("picks up a panel that appears later", async () => {
    renderTree(PANELS);
    await act(async () => {
      const el = document.createElement("section");
      el.id = "delta";
      el.setAttribute("data-settings-section", "");
      el.innerHTML = "<h2>Delta</h2>";
      document.querySelector("[data-settings-page]")!.appendChild(el);
      await new Promise((r) => setTimeout(r, 50));
    });
    expect(screen.getByRole("treeitem", { name: "Delta" })).toBeInTheDocument();
  });

  it("keeps one tab stop and moves it with the arrow keys, Home and End", async () => {
    const user = userEvent.setup();
    renderTree(PANELS);
    const items = screen.getAllByRole("treeitem");
    expect(items.filter((e) => e.getAttribute("tabindex") === "0")).toHaveLength(1);
    items[0].focus();
    await user.keyboard("{ArrowDown}");
    expect(items[1]).toHaveFocus();
    await user.keyboard("{End}");
    expect(items[2]).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(items[2]).toHaveFocus();
    await user.keyboard("{Home}");
    expect(items[0]).toHaveFocus();
  });

  it("Enter on an entry puts the panel's id in the URL hash and moves to the panel", async () => {
    const user = userEvent.setup();
    renderTree(PANELS);
    screen.getByRole("treeitem", { name: "Beta" }).focus();
    await user.keyboard("{Enter}");
    expect(screen.getByTestId("hash")).toHaveTextContent("#beta");
    await waitFor(() => expect(document.getElementById("beta")).toHaveFocus());
    expect(scrolledTo).toEqual(["beta"]);
  });

  it("renders nothing when the page has no anchored panels", () => {
    renderTree([]);
    expect(screen.queryByRole("tree")).toBeNull();
  });
});

describe("the side panel width (#1820)", () => {
  it("clamps to the limits and falls back to the default for rubbish", () => {
    expect(clampNavWidth(10)).toBe(NAV_WIDTH.min);
    expect(clampNavWidth(10_000)).toBe(NAV_WIDTH.max);
    expect(clampNavWidth(Number.NaN)).toBe(NAV_WIDTH.default);
    expect(NAV_WIDTH.default).toBe(206);
  });

  it("remembers what was saved and clamps what it reads", () => {
    expect(readNavWidth()).toBe(NAV_WIDTH.default);
    saveNavWidth(300);
    expect(readNavWidth()).toBe(300);
    window.localStorage.setItem("retnd.nav.width", "99999");
    expect(readNavWidth()).toBe(NAV_WIDTH.max);
    window.localStorage.setItem("retnd.nav.width", "wide");
    expect(readNavWidth()).toBe(NAV_WIDTH.default);
  });
});

describe("NavResizeHandle (#1820)", () => {
  it("is a focusable vertical separator carrying its value and limits", () => {
    render(<NavResizeHandle width={220} onChange={() => {}} />);
    const h = screen.getByRole("separator", { name: "Resize side panel" });
    expect(h).toHaveAttribute("aria-orientation", "vertical");
    expect(h).toHaveAttribute("aria-valuenow", "220");
    expect(h).toHaveAttribute("aria-valuemin", String(NAV_WIDTH.min));
    expect(h).toHaveAttribute("aria-valuemax", String(NAV_WIDTH.max));
    expect(h).toHaveAttribute("tabindex", "0");
  });

  it("changes width with the arrow keys, Home and End, inside the limits", () => {
    const seen: number[] = [];
    render(<NavResizeHandle width={220} onChange={(w) => seen.push(w)} />);
    const h = screen.getByRole("separator", { name: "Resize side panel" });
    fireEvent.keyDown(h, { key: "ArrowRight" });
    fireEvent.keyDown(h, { key: "ArrowLeft" });
    fireEvent.keyDown(h, { key: "Home" });
    fireEvent.keyDown(h, { key: "End" });
    expect(seen[0]).toBeGreaterThan(220);
    expect(seen[1]).toBeLessThan(220);
    expect(seen[2]).toBe(NAV_WIDTH.min);
    expect(seen[3]).toBe(NAV_WIDTH.max);
  });
});
