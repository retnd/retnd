import type { EncryptionKey, EncryptionPolicy, KeptReference, KeyStatus, ReencryptPlan } from "@shared/types/encryption";
import { bytes } from "@shared/utilities/format";

const STATE_WORDS: Record<KeyStatus, string> = { active: "Active", superseded: "Superseded", retired: "Retired" };

const STATE_COPY: Record<KeyStatus, string> = {
  active: "New copies are written under this key.",
  superseded: "Nothing new is written under this key. Copies already under it stay readable.",
  retired: "Out of service. No active copy records it."
};

export const keyStateWord = (status: KeyStatus): string => STATE_WORDS[status] ?? status;

export const keyStateCopy = (status: KeyStatus): string | null => STATE_COPY[status] ?? null;

export const holderWord = (k: Pick<EncryptionKey, "provider">): string => (k.provider === "external" ? "External" : "Managed");

export const keyUnresolvable = (k: Pick<EncryptionKey, "status" | "resolvable" | "resolvability">): boolean =>
  k.status !== "retired" && !k.resolvable && k.resolvability !== "not_checked";

const activeExternal = (keys: readonly EncryptionKey[]) => keys.filter((k) => k.status === "active" && k.provider === "external");

export function providerKeyOf(keys: readonly EncryptionKey[]): EncryptionKey | null {
  const external = activeExternal(keys);
  if (external.length === 0) return null;
  return external.reduce((newest, k) => (k.createdAt > newest.createdAt ? k : newest));
}

export const externalWriter = (p: Pick<EncryptionPolicy, "keyProvider" | "sets">): boolean =>
  p.keyProvider.kind === "external" || p.sets.some((s) => s.keyProvider.kind === "external" || s.effectiveKeyProvider.kind === "external");

export function supersedable(keys: readonly EncryptionKey[], kept: readonly KeptReference[], writer = true): EncryptionKey[] {
  const external = activeExternal(keys);
  if (!writer) return external;
  const newest = providerKeyOf(keys);
  const lastYielded = new Set(kept.map((r) => r.lastKeyId).filter((id): id is string => id !== null));
  return external.filter((k) => lastYielded.has(k.id) || (newest !== null && k.id !== newest.id && k.createdAt < newest.createdAt));
}

export function supersedeNote(key: EncryptionKey, kept: readonly KeptReference[], writer: boolean): string {
  if (!writer) return "no longer written by any provider";
  if (kept.some((r) => r.lastKeyId === key.id)) return "last yielded by a reference kept for reading";
  return "a newer active external key exists";
}

const plural = (n: number, one: string, many: string) => (n === 1 ? one : many);

export function byteLines(plan: ReencryptPlan): string[] {
  const lines: string[] = [];
  let writes = false;
  for (const m of plan.media) {
    if (m.bytesWritten > 0) {
      writes = true;
      lines.push("would write at most " + bytes(m.bytesWritten) + " to " + m.medium + ", and read it back once to verify it");
    } else if (m.medium === "local") {
      lines.push("would read " + bytes(m.bytesRead) + " from local (the local copy, a read of this host's disk and not egress)");
    } else {
      lines.push("would read " + bytes(m.bytesRead) + " from " + m.medium + " (the copies as stored)");
    }
  }
  if (writes) lines.push("a run that resumes after an interruption reads it once more before retiring the old copy");
  if (plan.sizesUnknown > 0) {
    lines.push(
      plan.sizesUnknown + " " + plural(plan.sizesUnknown, "copy has", "copies have") + " no recorded size and " +
        plural(plan.sizesUnknown, "is", "are") + " not in these totals"
    );
  }
  return lines;
}
