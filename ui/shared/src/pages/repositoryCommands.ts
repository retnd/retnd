import { shellQuote } from "@shared/pages/snapshotCommands";

export function repositoryMaintenanceRunCommand(domain: string, full: boolean): string {
  return "retnd repository maintenance run " + shellQuote(domain) + (full ? " --full" : "");
}

export function repositoryCreateCommand(args: {
  domain: string;
  isolation?: "shared" | "isolated";
  description?: string;
  location?: string;
  medium?: string;
  owner?: "this" | "another-instance";
  passphrase?: { kind: "generate" } | { kind: "file" | "env"; value: string };
}): string {
  const passphrase = args.passphrase;
  return (
    "retnd repository create " + shellQuote(args.domain) +
    (args.isolation ? " --isolation " + args.isolation : "") +
    (args.description ? " --description " + shellQuote(args.description) : "") +
    (args.location ? " --location " + shellQuote(args.location) : "") +
    (args.medium ? " --medium " + shellQuote(args.medium) : "") +
    (args.owner ? " --owner " + args.owner : "") +
    (passphrase?.kind === "file" && passphrase.value ? " --passphrase-file " + shellQuote(passphrase.value) : "") +
    (passphrase?.kind === "env" && passphrase.value ? " --passphrase-env " + shellQuote(passphrase.value) : "") +
    (passphrase?.kind === "generate" ? " --generate-passphrase" : "")
  );
}

export function passphraseExportCommand(domain: string, destination: string): string {
  return "retnd repository passphrase export " + shellQuote(domain) + " --to " + (destination === "" ? "FILE" : shellQuote(destination));
}

export function passphraseConfirmExportCommand(domain: string): string {
  return "retnd repository passphrase confirm-export " + shellQuote(domain);
}
