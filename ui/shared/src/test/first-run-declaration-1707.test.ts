import { describe, expect, it } from "vitest";
import { createMockApi } from "@shared/api/mock";
import type { CreateBackupSetRequest, RepositoryDomainDeclaration } from "@shared/api/contracts";

const base: CreateBackupSetRequest = {
  name: "photos",
  remoteType: "local",
  host: "",
  port: 0,
  user: "",
  sshKeyId: "",
  knownHostsLine: "",
  remotePath: "/srv/photos",
  localPath: "",
  include: [],
  engine: "kopia"
};

const answers: RepositoryDomainDeclaration = { isolation: "isolated", generatePassphrase: true, location: "/data/backups" };

type Scenario = NonNullable<Parameters<typeof createMockApi>[0]>;

const firstRun = (req: Partial<CreateBackupSetRequest>, scenario: Scenario = "first-run") =>
  createMockApi(scenario).completeFirstRun({ ...base, ...req });

const refusedWith = async (p: Promise<unknown>, code: string, sentence: string | RegExp) => {
  const e = (await p.then(
    () => {
      throw new Error("expected a refusal");
    },
    (err: unknown) => err
  )) as { api: { code: string; message: string } };
  expect(e.api.code).toBe(code);
  expect(e.api.message).toMatch(sentence);
};

describe("#1707 the mock's first create refuses what core/service refuses", () => {
  it("an incremental set with no domain at all", async () => {
    await refusedWith(firstRun({ engine: undefined }), "INVALID_REQUEST", /needs a repository domain to keep them in/);
  });

  it("a domain nothing declares, with no declaration", async () => {
    await refusedWith(firstRun({ repositoryDomain: "home" }), "INVALID_REQUEST", /is not declared in this deployment/);
  });

  it("a declaration with no isolation answer", async () => {
    await refusedWith(
      firstRun({ repositoryDomain: "home", repositoryDomainDeclaration: { ...answers, isolation: "" as "isolated" } }),
      "INVALID_REQUEST",
      /needs its isolation answer and there is no default/
    );
  });

  it("a declaration with both passphrase answers, or neither", async () => {
    await refusedWith(
      firstRun({ repositoryDomain: "home", repositoryDomainDeclaration: { ...answers, passphrase: { file: "/etc/retnd/p" } } }),
      "INVALID_REQUEST",
      /not both/
    );
    await refusedWith(
      firstRun({ repositoryDomain: "home", repositoryDomainDeclaration: { ...answers, generatePassphrase: false } }),
      "INVALID_REQUEST",
      /needs its passphrase answer/
    );
  });

  it("a fresh install with no location, or one that is not absolute", async () => {
    await refusedWith(
      firstRun({ repositoryDomain: "home", repositoryDomainDeclaration: { ...answers, location: undefined } }),
      "INVALID_REQUEST",
      /has no storage location yet/
    );
    await refusedWith(
      firstRun({ repositoryDomain: "home", repositoryDomainDeclaration: { ...answers, location: "data" } }),
      "INVALID_REQUEST",
      /is not an absolute path/
    );
  });

  it("a declaration beside an artifact set", async () => {
    await refusedWith(
      firstRun({ engine: "artifact", repositoryDomain: "home", repositoryDomainDeclaration: answers }),
      "INVALID_REQUEST",
      /declared beside an incremental set only/
    );
  });

  it("the gate, the planted maintenance record, an unsafe secrets directory and a passphrase already there", async () => {
    const req = { repositoryDomain: "home", repositoryDomainDeclaration: answers };
    await refusedWith(firstRun(req, "first-run-engine-off"), "INCREMENTAL_ENGINE_DISABLED", /turned off/);
    await refusedWith(firstRun(req, "first-run-maintained-elsewhere"), "REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE", /--repository-owner another-instance/);
    await refusedWith(firstRun(req, "first-run-secrets-unsafe"), "REPOSITORY_SECRETS_DIRECTORY_UNSAFE", /nothing was generated/);
    await refusedWith(firstRun(req, "first-run-passphrase-exists"), "REPOSITORY_PASSPHRASE_EXISTS", /never written over/);
  });

  it("a refusal configures nothing, and the retry with the recovery answer declares the domain without claiming it", async () => {
    const api = createMockApi("first-run-maintained-elsewhere");
    const req = { ...base, repositoryDomain: "home", repositoryDomainDeclaration: answers };
    await refusedWith(api.completeFirstRun(req), "REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE", /holds maintenance for home/);
    expect((await api.getFirstRunStatus()).configured).toBe(false);
    await api.completeFirstRun({ ...req, repositoryDomainDeclaration: { ...answers, maintenanceOwner: "another-instance" } });
    const listed = (await api.listRepositories()).repositories.find((r) => r.domain === "home");
    expect(listed?.passphraseCustody).toBe("generated");
    expect(listed?.mayShare).toBe(false);
  });

  it("a deployment on its default settings has no backup root, so the declaration's location becomes it", async () => {
    const api = createMockApi("fresh-defaults");
    await refusedWith(
      api.createBackupSet({ ...base, repositoryDomain: "home", repositoryDomainDeclaration: { isolation: "isolated", generatePassphrase: true } }),
      "INVALID_REQUEST",
      /has no storage location yet/
    );
    await api.createBackupSet({ ...base, repositoryDomain: "home", repositoryDomainDeclaration: answers });
    expect((await api.listRepositories()).repositories.map((r) => r.domain)).toEqual(["home"]);
    expect((await api.getSettings()).capacity.backupRoot).toBe("/data/backups");
  });

  it("a kopia create carrying an artifact-only key is refused the way config.Validate refuses it", async () => {
    const api = createMockApi("default");
    await refusedWith(
      api.createBackupSet({ ...base, repositoryDomain: "primary-nas", localPath: "/data/backups/photos", completionStrategy: "marker" }),
      "INVALID_REQUEST",
      /invalid config \(2 problems\): - sources\[0\]\.backup_sets\[0\]: local_path is only read by the "artifact" engine, and this set runs the "kopia" engine; remove the key, or set engine: artifact - sources\[0\]\.backup_sets\[0\]: completion\.strategy is only read by the "artifact" engine/
    );
    await refusedWith(
      api.createBackupSet({ ...base, repositoryDomain: "primary-nas", include: ["*.jpg"] }),
      "INVALID_REQUEST",
      /\(1 problem\): - sources\[0\]\.backup_sets\[0\]: include is only read by the "artifact" engine/
    );
  });

  it("a configured create refuses a domain already declared and a location away from the backup root", async () => {
    const api = createMockApi("default");
    await refusedWith(
      api.createBackupSet({ ...base, repositoryDomain: "primary-nas", repositoryDomainDeclaration: { isolation: "shared", generatePassphrase: true } }),
      "REPOSITORY_DOMAIN_EXISTS",
      /leave the declaration out/
    );
    await refusedWith(
      api.createBackupSet({ ...base, repositoryDomain: "fresh", repositoryDomainDeclaration: { ...answers, location: "/elsewhere" } }),
      "INVALID_REQUEST",
      /stores a repository domain under \/data\/backups/
    );
    await api.createBackupSet({ ...base, repositoryDomain: "fresh", repositoryDomainDeclaration: { isolation: "isolated", generatePassphrase: true } });
    expect((await api.listRepositories()).repositories.some((r) => r.domain === "fresh")).toBe(true);
  });
});
