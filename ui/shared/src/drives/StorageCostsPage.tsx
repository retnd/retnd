import "./drives.css";
import { useApi } from "@shared/api/ApiContext";
import { useAsync } from "@shared/hooks/useAsync";
import { describeFailure, isNothingThereYet, nothingThereYetCopy } from "@shared/api/failure";
import { PageHeader } from "@shared/components/PageHeader";
import { settingsLink } from "@shared/utilities/routes";
import { Link } from "react-router-dom";
import { cellText, formatMoney, minimumStorageText } from "./costFormat";
import { MISSING } from "./driveText";
import type { CostColumn, CostRowKey, StorageCostTable } from "./types";

const ROWS: Array<{ key: CostRowKey; label: (all: boolean) => string }> = [
  { key: "storedPerGbMonth", label: () => "Stored, per GB and month" },
  { key: "perThousandWrites", label: () => "1,000 writes (PUT)" },
  { key: "perThousandReads", label: () => "1,000 reads (GET)" },
  { key: "perGbWritten", label: () => "Per GB written" },
  { key: "perGbReadBack", label: () => "Per GB read back" },
  { key: "perGbSentOut", label: () => "Per GB sent out" },
  { key: "monthlyForSet", label: (all) => (all ? "Per month for everything, at the rate you use it" : "Per month for this set, at the rate you use it") },
  { key: "fullRestore", label: () => "One full restore" }
];

const countText = (n: number | null) => (n === null ? MISSING : String(n));

function Missing({ children }: { children?: string }) {
  return <span className="cost-table__missing">{children ?? MISSING}</span>;
}

function Value({ text }: { text: string }) {
  return text === MISSING ? <Missing /> : <>{text}</>;
}

function minimumCell(c: CostColumn) {
  if (c.kind === "drive") return <>not applicable</>;
  const text = minimumStorageText(c.minimumStorageDays);
  if (text === MISSING) return <Missing />;
  return <>{text}{c.earlyDeleteCharged ? ", early delete is charged" : ""}</>;
}

function lifeCell(c: CostColumn) {
  if (c.kind === "provider") return <>not applicable</>;
  if (c.limitedBy === "writes") return <>Wear is charged to writes (rated endurance)</>;
  if (c.limitedBy === "age") return <>Wear is charged to storage (age limit or warranty)</>;
  return <Missing />;
}

function CostTable({ table }: { table: StorageCostTable }) {
  const all = table.set === null;
  const title = all ? "Everything" : table.set;
  return (
    <section className="card" aria-label={"Costs for " + title}>
      <div className="card__header"><h2 className="eyebrow">{title}</h2></div>
      <div className="table-scroll">
        <table className="table cost-table" data-testid={"cost-table-" + (all ? "all" : table.set)}>
          <thead>
            <tr>
              <th scope="col"><span className="visually-hidden">What is priced</span></th>
              {table.columns.map((c) => <th scope="col" key={c.id}>{c.label}</th>)}
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">Copies</th>
              {table.columns.map((c) => <td key={c.id}><Value text={countText(c.copies)} /></td>)}
            </tr>
            <tr>
              <th scope="row">Places</th>
              {table.columns.map((c) => <td key={c.id}><Value text={countText(c.places)} /></td>)}
            </tr>
            {ROWS.slice(0, 6).map((r) => (
              <tr key={r.key}>
                <th scope="row">{r.label(all)}</th>
                {table.columns.map((c) => (
                  <td key={c.id}>
                    <Value text={cellText(c.cells[r.key], table.currency)} />
                    {c.cells[r.key].value === null && c.cells[r.key].reason ? <span className="cost-table__why">{c.cells[r.key].reason}</span> : null}
                  </td>
                ))}
              </tr>
            ))}
            <tr>
              <th scope="row">Minimum storage time</th>
              {table.columns.map((c) => <td key={c.id}>{minimumCell(c)}</td>)}
            </tr>
            <tr>
              <th scope="row">What limits a drive's life</th>
              {table.columns.map((c) => <td key={c.id}>{lifeCell(c)}</td>)}
            </tr>
            {ROWS.slice(6).map((r) => (
              <tr key={r.key}>
                <th scope="row">{r.label(all)}</th>
                {table.columns.map((c) => (
                  <td key={c.id}>
                    <b><Value text={formatMoney(c.cells[r.key].value, table.currency)} /></b>
                    {c.cells[r.key].value === null && c.cells[r.key].reason ? <span className="cost-table__why">{c.cells[r.key].reason}</span> : null}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

export function StorageCostsPage({ readOnly }: { readOnly: boolean }) {
  const api = useApi();
  const tables = useAsync(async () => {
    const sets = await api.listSets();
    return Promise.all([api.getStorageCosts(), ...sets.map((s) => api.getStorageCosts(s.id))]);
  }, [api]);
  const first = tables.data?.[0];
  return (
    <div data-testid="storage-costs-page" data-read-only={readOnly}>
      <PageHeader title="Storage costs" subtitle="Your drives next to the providers you picked, in the same units" />
      {tables.error ? <p>{isNothingThereYet(tables.error) ? nothingThereYetCopy() : describeFailure(tables.error, "could not read the storage costs").message}</p> : null}
      {first ? (
        <div style={{ display: "flex", flexDirection: "column", gap: 14 }}>
          <div className="card"><div className="card__body" style={{ display: "flex", flexDirection: "column", gap: 8 }}>
            <p className="cost-note" data-testid="price-file-date">
              Prices as of {first.priceFile.collectedOn ?? MISSING}.
            </p>
            <p className="cost-note" data-testid="price-file-note">
              {first.priceFile.source === "custom"
                ? "These come from your own price file. Nothing is fetched from the internet on its own."
                : "These come from the price file that ships with retnd. Nothing is fetched from the internet on its own."}
            </p>
            <p className="cost-note" data-testid="cost-caveat">
              A drive at home is one copy in one place, while object storage keeps several copies in separate buildings. They are not the same product, so read the copies and places rows beside the price. This is an estimate: taxes and discounts are left out.
            </p>
          </div></div>
          {first.columns.length === 0 ? (
            <p data-testid="costs-empty">
              Nothing to compare yet. Add drives under <span className="mono">drives.devices</span> and pick providers under <span className="mono">storage_costs.compare</span>, or do it in <Link className="alink" to={settingsLink("assurance")}>Settings</Link>.
            </p>
          ) : (
            tables.data!.map((t) => <CostTable key={t.set ?? "all"} table={t} />)
          )}
        </div>
      ) : null}
    </div>
  );
}
