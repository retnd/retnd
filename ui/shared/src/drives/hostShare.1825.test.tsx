import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import "@shared/design-system/components.css";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { StorageCostSettingsCard } from "./StorageCostSettingsCard";

afterEach(cleanup);

describe("the host share says how it is charged (#1825, N8)", () => {
  it("says the full share lands on every drive column", async () => {
    render(
      <MemoryRouter>
        <ApiProvider api={createMockApi()}>
          <StorageCostSettingsCard readOnly={false} />
        </ApiProvider>
      </MemoryRouter>
    );
    expect(await screen.findByTestId("cost-share-note")).toHaveTextContent(/in full to every drive column/);
  });
});
