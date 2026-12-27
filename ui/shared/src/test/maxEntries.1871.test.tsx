import { afterEach, describe, expect, it } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi, resetMockFixtures } from "@shared/api/mock";
import type { BackupSetPatch, RetndApi } from "@shared/api/contracts";
import { BackupSetConfigurationCard } from "@shared/pages/BackupSetConfigurationCard";

afterEach(() => {
  resetMockFixtures();
});

async function openCard() {
  const real = createMockApi();
  const patches: BackupSetPatch[] = [];
  const api: RetndApi = {
    ...real,
    updateBackupSet: (source, set, patch) => {
      patches.push(patch);
      return real.updateBackupSet(source, set, patch);
    }
  };
  const mount = async () => {
    const set = (await api.listSets()).find((s) => s.id === "production/postgres-primary")!;
    return render(
      <ApiProvider api={api}>
        <BackupSetConfigurationCard set={set} readOnly={false} onSaved={() => undefined} />
      </ApiProvider>
    );
  };
  return { patches, mount };
}

const edit = () => act(async () => { fireEvent.click(screen.getByRole("button", { name: "Edit incremental settings" })); });
const type = (value: string) => act(async () => { fireEvent.change(screen.getByLabelText("Most files and directories in one run"), { target: { value } }); });
const saveButton = () => screen.getByRole("button", { name: "Save incremental settings" });
const save = () => act(async () => { fireEvent.click(saveButton()); });

describe("#1871 the entry ceiling on the configuration card", () => {
  it("reads no ceiling, sets one on its own and takes it away with an empty box", async () => {
    const { patches, mount } = await openCard();
    const first = await mount();
    expect(screen.getByText("No ceiling")).toBeTruthy();
    await edit();
    await type("500000");
    await save();
    expect(patches).toEqual([{ maxEntries: 500000 }]);
    first.unmount();

    await mount();
    expect(screen.getByText((500000).toLocaleString())).toBeTruthy();
    await edit();
    await type("");
    await save();
    expect(patches[1]).toEqual({ maxEntries: 0 });
  });

  it("refuses a value that is not a whole number", async () => {
    const { mount } = await openCard();
    await mount();
    await edit();
    for (const bad of ["-1", "1.5"]) {
      await type(bad);
      expect(saveButton()).toBeDisabled();
      expect(screen.getByText("Enter a whole number, or leave this empty for no ceiling.")).toBeTruthy();
    }
  });
});
