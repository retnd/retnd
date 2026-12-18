import { StatusBadge } from "@shared/components/StatusBadge";
import { granularityLabel } from "@shared/pages/retentionChain";
import { bucketLabel } from "@shared/utilities/bucketLabel";
import type { RetentionSlot, RetentionTierSlots } from "@shared/types/backup";

function SlotRow({ granularity, slot }: { granularity: string; slot: RetentionSlot }) {
  if (slot.backup === undefined)
    return (
      <tr data-testid="retention-slot" data-filled="false">
        <td className="mono">{slot.slot}</td>
        <td colSpan={4}>
          <span data-testid="slot-empty" style={{ color: "var(--text-3)" }}>
            Empty
          </span>
        </td>
      </tr>
    );
  return (
    <tr data-testid="retention-slot" data-filled="true">
      <td className="mono">{slot.slot}</td>
      <td className="mono">{slot.bucket ? bucketLabel(granularity, slot.bucket) : ""}</td>
      <td className="mono" style={{ overflowWrap: "anywhere" }}>{slot.backup}</td>
      <td className="mono">{slot.date}</td>
      <td>
        <span data-testid="slot-verified">
          <StatusBadge tone="ok" icon="success">Verified</StatusBadge>
        </span>
      </td>
    </tr>
  );
}

export function RetentionSlots({ tiers }: { tiers: RetentionTierSlots[] }) {
  if (tiers.length === 0) return null;
  return (
    <div data-testid="retention-slots" style={{ display: "flex", flexDirection: "column", gap: 14 }}>
      {tiers.map((t) => (
        <div key={t.tier} data-testid="retention-slots-tier" data-tier={t.tier} className="table-scroll">
          <table className="table" style={{ fontSize: "var(--text-sm)" }}>
            <caption style={{ textAlign: "left", padding: "0 0 6px", color: "var(--text)", fontWeight: 600 }}>
              {t.tier + " · " + granularityLabel(t.granularity) + " · " + t.slots.filter((s) => s.backup !== undefined).length + " of " + t.keep + " slots filled"}
            </caption>
            <thead>
              <tr>
                <th scope="col">Slot</th>
                <th scope="col">Bucket</th>
                <th scope="col">Backup</th>
                <th scope="col">Date</th>
                <th scope="col">Verified</th>
              </tr>
            </thead>
            <tbody>
              {t.slots.map((s) => (
                <SlotRow key={s.slot} granularity={t.granularity} slot={s} />
              ))}
            </tbody>
          </table>
        </div>
      ))}
    </div>
  );
}

export function DisplacedBy({ backup }: { backup: string }) {
  return (
    <span data-testid="displaced-by" style={{ color: "var(--text-2)", fontSize: "var(--text-sm)" }}>
      {"Slot taken by "}
      <span className="mono">{backup}</span>
    </span>
  );
}
