import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import type { Scenario } from "@shared/api/mock";
import { StorageCostsPage } from "./StorageCostsPage";

afterEach(cleanup);

async function show(scenario: Scenario = "default") {
  render(
    <MemoryRouter>
      <ApiProvider api={createMockApi(scenario)}>
        <StorageCostsPage readOnly={false} />
      </ApiProvider>
    </MemoryRouter>
  );
  return screen.findByTestId("cost-table-all");
}

describe("the cost comparison (#1827)", () => {
  it("says what it was worked out for", async () => {
    await show();
    const usage = await screen.findByTestId("cost-usage");
    expect(usage).toHaveTextContent(/stored/);
    expect(usage).toHaveTextContent(/written a month/);
  });

  it("has one table for everything and one for each set", async () => {
    const all = await show();
    expect(all).toBeInTheDocument();
    const tables = await screen.findAllByTestId(/^cost-table-/);
    expect(tables.length).toBeGreaterThan(2);
    expect(await screen.findByTestId("cost-table-production/postgres-primary")).toBeInTheDocument();
  });

  it("puts your drives next to the providers you picked", async () => {
    const all = await show();
    const heads = within(all).getAllByRole("columnheader").map((h) => h.textContent ?? "");
    expect(heads.join("|")).toContain("Samsung 990 PRO");
    expect(heads.join("|")).toContain("aws/standard/us-east-1");
    expect(heads.join("|")).toContain("backblaze/b2");
    expect(heads.join("|")).toContain("cloudflare/r2");
  });

  it("has a row for each price in the issue", async () => {
    const all = await show();
    for (const name of [
      /stored, per GB and month/i, /1,000 writes/i, /1,000 reads/i, /per GB written/i, /per GB read back/i,
      /per GB sent out/i, /minimum storage time/i, /per month for (this set|everything)/i, /one full restore/i
    ]) {
      expect(within(all).getByRole("rowheader", { name })).toBeInTheDocument();
    }
  });

  it("shows copies and places beside the price", async () => {
    const all = await show();
    const copies = within(all).getByRole("row", { name: /^copies/i });
    expect(copies).toHaveTextContent("1");
    expect(copies).toHaveTextContent("not stated by the provider");
    expect(within(all).getByRole("row", { name: /^places/i })).toHaveTextContent("at least 3 zones");
  });

  it("shows a missing price as missing and gives the reason", async () => {
    const all = await show();
    const missing = within(all).getAllByText("missing");
    expect(missing.length).toBeGreaterThan(0);
    expect(all).toHaveTextContent(/no price has been entered for this drive/i);
    expect(all.textContent ?? "").not.toMatch(/\b0\.00 USD\b.*no price has been entered/);
  });

  it("says which of writes or age limits a drive's life", async () => {
    const all = await show();
    expect(all).toHaveTextContent(/wear is charged to writes/i);
    expect(all).toHaveTextContent(/wear is charged to storage/i);
  });

  it("shows the date of the price file and says nothing is fetched", async () => {
    await show();
    expect(await screen.findByTestId("price-file-date")).toHaveTextContent("2026-12-24");
    expect(screen.getByTestId("price-file-note")).toHaveTextContent(/nothing is fetched from the internet/i);
  });

  it("says the products differ and that it is an estimate", async () => {
    await show();
    expect(screen.getByTestId("cost-caveat")).toHaveTextContent(/not the same product/i);
    expect(screen.getByTestId("cost-caveat")).toHaveTextContent(/taxes and discounts/i);
  });

  it("says the price file is the operator's own when it is", async () => {
    await show("costs-custom-file");
    expect(await screen.findByTestId("price-file-note")).toHaveTextContent(/your own price file/i);
  });

  it("shows what a provider says about redundancy, with its source, and never a zero for copies", async () => {
    const all = await show();
    const row = within(all).getByRole("row", { name: /what the provider says about redundancy/i });
    expect(row).toHaveTextContent("designed durability 99.999999999%");
    expect(row.querySelector("a")).toHaveAttribute("href", "https://example.com/durability");
    expect(within(all).getByRole("row", { name: /^copies/i })).not.toHaveTextContent(/\b0\b/);
  });

  it("shows a total with some parts missing as at least, with the reason", async () => {
    const all = await show();
    expect(all).toHaveTextContent(/at least 0\.60 USD/);
  });

  it("lists what a provider's monthly figure is made of and where its prices come from", async () => {
    const all = await show();
    expect(within(all).getAllByText("What is in it").length).toBeGreaterThan(0);
    expect(within(all).getByRole("row", { name: /prices from/i })).toHaveTextContent("2026-12-24");
  });

  it("says when no drives or providers are set up", async () => {
    render(
      <MemoryRouter>
        <ApiProvider api={createMockApi("costs-empty")}>
          <StorageCostsPage readOnly={false} />
        </ApiProvider>
      </MemoryRouter>
    );
    expect(await screen.findByTestId("costs-empty")).toHaveTextContent(/storage_costs\.compare/);
  });
});