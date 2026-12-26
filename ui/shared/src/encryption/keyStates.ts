import type { EncryptionKey, EncryptionPolicy, KeptReference, KeyStatus, ReencryptPlan } from "@shared/types/encryption";
import { bytes } from "@shared/utilities/format";
import type { ChipState } from "./EncryptionChips";

const STATE_WORDS: Record<KeyStatus, string> = { active: "Active", superseded: "Superseded", retired: "Retired" };

const NOT_WRITTEN_COPY = "Nothing new is written under this key while an external key reference is in force. Copies already under it stay readable.";

const STATE_COPY: Record<KeyStatus, string> = {
  active: "New copies are written under this key.",
  superseded: "Nothing new is written under this key. Copies already under it stay readable.",
  retired: "Out of service. No active copy records it."
};

export const keyStateWord = (status: KeyStatus): string => STATE_WORDS[status] ?? status;

export const keyStateCopy = (status: KeyStatus, written = true): string | null =>
  status === "active" && !written ? NOT_WRITTEN_COPY : STATE_COPY[status] ?? null;

export const holderWord = (k: Pick<EncryptionKey, "provider">): string => (k.provider === "external" ? "External" : "Managed");

export const keyUnresolvable = (k: Pick<EncryptionKey, "status" | "resolvable" | "resolvability">): boolean =>
  k.status !== "retired" && !k.resolvable && k.resolvability !== "not_checked";

const activeExternal = (keys: readonly EncryptionKey[]) => keys.filter((k) => k.status === "active" && k.provider === "external");

export function providerKeyOf(keys: readonly EncryptionKey[]): EncryptionKey | null {
  const external = activeExternal(keys);
  if (external.length === 0) return null;
  return external.reduce((newest, k) => (k.createdAt > newest.createdAt ? k : newest));
}

export interface Holder {
  id: string;
  key: EncryptionKey | null;
  resolved: boolean;
}

export function holderOf(p: Pick<EncryptionPolicy, "keyProvider">, keys: readonly EncryptionKey[]): Holder | null {
  if (p.keyProvider.kind === "managed") {
    const managed = keys.find((k) => k.status === "active" && k.provider !== "external");
    return managed ? { id: managed.id, key: managed, resolved: true } : null;
  }
  if (p.keyProvider.kind !== "external") return null;
  const last = p.keyProvider.lastKeyId ?? null;
  if (last !== null) return { id: last, key: keys.find((k) => k.id === last) ?? null, resolved: true };
  const newest = providerKeyOf(keys);
  return newest ? { id: newest.id, key: newest, resolved: false } : null;
}

export const holderKey = (p: Pick<EncryptionPolicy, "keyProvider">, keys: readonly EncryptionKey[]): EncryptionKey | null => holderOf(p, keys)?.key ?? null;

export function referenceUnresolved(r: KeptReference, keys: readonly EncryptionKey[]): boolean {
  if (r.lastKeyId === null) return true;
  const holder = keys.find((k) => k.id === r.lastKeyId);
  return holder !== undefined && holder.resolvability !== "resolves";
}

export function keysRemovedWithTheBlock(p: Pick<EncryptionPolicy, "keyProvider">, kept: readonly KeptReference[], keys: readonly EncryptionKey[]): EncryptionKey[] {
  const named = new Set<string>();
  let unresolved = false;
  for (const r of kept) {
    if (r.lastKeyId !== null) named.add(r.lastKeyId);
    if (referenceUnresolved(r, keys)) unresolved = true;
  }
  if (p.keyProvider.kind === "external") {
    const last = p.keyProvider.lastKeyId ?? null;
    if (last !== null) named.add(last);
    if (referenceUnresolved({ index: -1, source: "", lastKeyId: last }, keys)) unresolved = true;
  }
  return keys.filter((k) => k.provider === "external" && k.copiesRecording > 0 && (named.has(k.id) || (unresolved && k.resolvability !== "resolves")));
}

const REFERENCE_STATE: Record<string, ChipState> = {
  file: "key-external-file",
  env: "key-external-env",
  command: "key-external-command"
};

export function holderChip(p: Pick<EncryptionPolicy, "keyProvider">, keys: readonly EncryptionKey[]): ChipState | null {
  const holder = holderOf(p, keys);
  if (p.keyProvider.kind === "managed") return holder ? "key-active" : null;
  if (p.keyProvider.kind !== "external") return null;
  if (!holder || !holder.resolved) return "key-external-unchecked";
  if (holder.key?.resolvability === "not_checked") return "key-external-unchecked";
  if (holder.key && !holder.key.resolvable) return "key-external-unreachable";
  return REFERENCE_STATE[p.keyProvider.source?.match(/^(file|env|command)\b/)?.[1] ?? ""] ?? "key-external";
}

export const managedWriter = (p: Pick<EncryptionPolicy, "keyProvider" | "sets">): boolean =>
  p.keyProvider.kind === "managed" || p.sets.some((s) => s.effectiveKeyProvider.kind === "managed");

export const externalWriter = (p: Pick<EncryptionPolicy, "keyProvider" | "sets">): boolean =>
  p.keyProvider.kind === "external" || p.sets.some((s) => s.keyProvider.kind === "external" || s.effectiveKeyProvider.kind === "external");

export function supersedable(keys: readonly EncryptionKey[], kept: readonly KeptReference[], writer = true, written: readonly string[] = []): EncryptionKey[] {
  const external = activeExternal(keys).filter((k) => !written.includes(k.id));
  if (!writer) return external;
  const newest = providerKeyOf(keys);
  const lastYielded = new Set(kept.map((r) => r.lastKeyId).filter((id): id is string => id !== null));
  return external.filter((k) => lastYielded.has(k.id) || (newest !== null && k.id !== newest.id && k.createdAt < newest.createdAt));
}

export const writtenKeys = (p: Pick<EncryptionPolicy, "keyProvider" | "sets">): string[] =>
  [p.keyProvider, ...p.sets.flatMap((s) => [s.keyProvider, s.effectiveKeyProvider])]
    .map((x) => x.lastKeyId ?? null)
    .filter((id): id is string => id !== null);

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
