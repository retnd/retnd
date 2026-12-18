import { shellQuote } from "./snapshotCommands";

export function retryMoveAsideCommand(artifactId: string): string {
  return "retnd retry " + shellQuote(artifactId) + " --move-copy-aside";
}
