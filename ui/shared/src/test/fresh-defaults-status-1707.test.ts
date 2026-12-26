import { describe, expect, it } from "vitest";
import { createMockApi } from "../api/mock";

describe("the mock's fresh-defaults scenario reports a first run that has been given defaults", () => {
  it("is configured, with the backup set step still pending and next", async () => {
    const status = await createMockApi("fresh-defaults").getFirstRunStatus();
    expect(status.configured).toBe(true);
    expect(status.steps?.backup_set).toBe("pending");
    expect(status.nextStep).toBe("backup_set");
  });

  it("leaves the ordinary scenario with nothing pending", async () => {
    const status = await createMockApi("default").getFirstRunStatus();
    expect(status.steps?.backup_set).toBe("done");
    expect(status.nextStep).toBe("none");
  });
});
