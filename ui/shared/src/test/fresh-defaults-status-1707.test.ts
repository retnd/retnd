import { describe, expect, it } from "vitest";
import { createMockApi } from "../api/mock";

const smtp = { host: "smtp.example.net", port: 587, security: "starttls", username: "u", from: "backups@example.net", password: "" } as never;
const newSet = {
  name: "api-server-nightly",
  sourceName: "api",
  host: "api-server.example.net",
  port: 22,
  user: "backup-agent",
  remotePath: "/var/backups/",
  localPath: "/data/backups/api-server/",
  include: ["*.dump"],
  engine: "artifact",
  sshKeyId: "k",
  disabled: false,
  readOnly: false
} as never;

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

  it("has the email step to do until the enrolment sets it up, and done after", async () => {
    const api = createMockApi("fresh-defaults");
    expect((await api.getFirstRunStatus()).steps?.email).toBe("pending");
    await api.enrollAdministrator("admin", "a long enough password", "backup-admin@example.com", smtp);
    expect((await api.getFirstRunStatus()).steps?.email).toBe("done");
  });

  it("counts no backups and nothing in quarantine, because nothing has run", async () => {
    const api = createMockApi("fresh-defaults");
    expect((await api.getHealth()).retainedCount).toBe(0);
    expect((await api.getHealth()).quarantinedCount).toBe(0);
    expect(await api.listQuarantine()).toHaveLength(0);
    expect(await api.listArtifacts()).toHaveLength(0);
  });

  it("lists the one set it just saved as degraded, with no artifact ever discovered", async () => {
    const api = createMockApi("fresh-defaults");
    await api.createBackupSet(newSet);
    const sets = await api.listSets();
    expect(sets).toHaveLength(1);
    expect(sets[0].state).toBe("degraded");
    expect(sets[0].stateNote).toBe("no artifact has ever been discovered for this backup set yet");
  });
});
