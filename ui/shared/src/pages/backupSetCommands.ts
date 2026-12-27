import type { RepositoryDomainDeclaration } from "@shared/api/contracts";
import { shellQuote } from "@shared/pages/snapshotCommands";

function goSeconds(value: number): string {
  if (value === 0) return "0s";
  const hours = Math.floor(value / 3600);
  const minutes = Math.floor((value % 3600) / 60);
  const seconds = value % 60;
  return (hours > 0 ? hours + "h" : "") + (minutes > 0 ? minutes + "m" : "") + (seconds > 0 ? seconds + "s" : "");
}

export function backupSetTwinCommand(args: {
  setId: string;
  repositoryDomain: string;
  name?: string;
  apply?: boolean;
}): string {
  const words = ["retnd", "backup-set", "twin", shellQuote(args.setId), "--repository-domain", shellQuote(args.repositoryDomain)];
  if (args.name) words.push("--name", shellQuote(args.name));
  if (args.apply) words.push("--apply");
  return words.join(" ");
}

export function backupSetCreateCommand(args: {
  sourceName?: string;
  name: string;
  remoteType: "local" | "sftp";
  remotePath: string;
  localPath: string;
  host?: string;
  port?: number;
  user?: string;
  sshKeyId?: string;
  knownHostsLine?: string;
  completionStrategy?: string;
  include?: string[];
  engine?: string;
  repositoryDomain?: string;
  repositoryDomainDeclaration?: RepositoryDomainDeclaration;
  sourceConsistency?: string;
  verificationLevel?: string;
  verificationSamplePercent?: number;
  verificationFullEverySeconds?: number;
  verificationRestoreDrillEverySeconds?: number;
  maxEntries?: number;
  disabled?: boolean;
  readOnly?: boolean;
  run?: boolean;
}): string {
  const words = ["retnd", "backup-set", "create", shellQuote((args.sourceName ?? "api") + "/" + args.name)];
  const flag = (name: string, value: string | undefined) => {
    if (value) words.push("--" + name, shellQuote(value));
  };
  flag("host", args.host);
  if (args.port) words.push("--port", String(args.port));
  flag("user", args.user);
  flag("remote-path", args.remotePath);
  flag("local-path", args.localPath);
  flag("ssh-key-id", args.sshKeyId);
  flag("known-hosts-line", args.knownHostsLine);
  flag("completion-strategy", args.completionStrategy);
  if (args.include && args.include.length > 0) flag("include", args.include.join(","));
  flag("engine", args.engine);
  flag("repository-domain", args.repositoryDomain);
  const declaration = args.repositoryDomainDeclaration;
  if (declaration) {
    flag("repository-isolation", declaration.isolation);
    if (declaration.generatePassphrase) words.push("--generate-repository-passphrase");
    flag("repository-passphrase-file", declaration.passphrase?.file);
    flag("repository-passphrase-env", declaration.passphrase?.env);
    flag("repository-location", declaration.location);
    flag("repository-owner", declaration.maintenanceOwner);
  }
  flag("source-consistency", args.sourceConsistency);
  flag("verification-level", args.verificationLevel);
  if (args.verificationSamplePercent !== undefined) words.push("--verification-sample-percent", String(args.verificationSamplePercent));
  if (args.verificationFullEverySeconds !== undefined) words.push("--verification-full-every", goSeconds(args.verificationFullEverySeconds));
  if (args.verificationRestoreDrillEverySeconds !== undefined)
    words.push("--verification-restore-drill-every", goSeconds(args.verificationRestoreDrillEverySeconds));
  if (args.maxEntries !== undefined) words.push("--max-entries", String(args.maxEntries));
  flag("remote-type", args.remoteType);
  if (args.disabled) words.push("--disabled");
  if (args.readOnly) words.push("--read-only");
  if (args.run) words.push("--run");
  return words.join(" ");
}
