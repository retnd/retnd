import "./drives.css";
import { useEffect, useState } from "react";
import { useApi } from "@shared/api/ApiContext";
import { useMounted } from "@shared/hooks/useMounted";
import { apiErrorOf, describeFailure, isNotConfigured } from "@shared/api/failure";
import type { StorageCostSettings, StorageCostSettingsPatch } from "./types";

const text = (v: number | null) => (v === null ? "" : String(v));
const num = (s: string): number | null => (s.trim() === "" ? null : Number(s));

interface Draft { power: string; currency: string; share: string; compare: string[]; priceFile: string }

const draftOf = (s: StorageCostSettings): Draft => ({
  power: text(s.powerPricePerKwh), currency: s.currency, share: text(s.hostSharePerMonth), compare: s.compare, priceFile: s.priceFile
});

export function StorageCostSettingsCard({ readOnly }: { readOnly: boolean }) {
  const api = useApi();
  const mounted = useMounted();
  const [saved, setSaved] = useState<StorageCostSettings | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [notConfigured, setNotConfigured] = useState(false);

  useEffect(() => {
    let live = true;
    api.getStorageCostSettings().then(
      (s) => { if (live) { setSaved(s); setDraft(draftOf(s)); } },
      (e: unknown) => {
        if (!live) return;
        if (isNotConfigured(apiErrorOf(e))) setNotConfigured(true);
        else setError(describeFailure(e, "could not read the price settings").message);
      }
    );
    return () => { live = false; };
  }, [api]);

  const set = (p: Partial<Draft>) => { setDraft((d) => (d ? { ...d, ...p } : d)); setDone(false); };
  const bad = (v: string) => v !== "" && !(Number(v) >= 0);
  const invalid = !!draft && (bad(draft.power) || bad(draft.share) || draft.currency.trim() === "");

  const patch = (): StorageCostSettingsPatch => {
    if (!saved || !draft) return {};
    const was = draftOf(saved);
    const p: StorageCostSettingsPatch = {};
    if (draft.power !== was.power) p.powerPricePerKwh = num(draft.power);
    if (draft.currency !== was.currency) p.currency = draft.currency.trim();
    if (draft.share !== was.share) p.hostSharePerMonth = num(draft.share);
    if (JSON.stringify(draft.compare) !== JSON.stringify(was.compare)) p.compare = draft.compare;
    if (draft.priceFile !== was.priceFile) p.priceFile = draft.priceFile.trim();
    return p;
  };
  const pending = Object.keys(patch()).length > 0;

  const save = async () => {
    setError(null);
    try {
      const s = await api.patchStorageCostSettings(patch());
      if (!mounted.current) return;
      setSaved(s); setDraft(draftOf(s)); setDone(true);
    } catch (e) {
      if (mounted.current) setError(describeFailure(e, "could not save").message);
    }
  };

  const toggle = (id: string) =>
    set({ compare: draft!.compare.includes(id) ? draft!.compare.filter((x) => x !== id) : [...draft!.compare, id] });

  return (
    <section className="card cost-settings" aria-label="Storage prices" data-testid="cost-settings">
      <div className="card__header"><h2 className="eyebrow">Storage prices</h2></div>
      <div className="card__body" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <p style={{ margin: 0 }}>
          What your own drives cost to run, and which providers to put next to them on the cost comparison. Nothing is fetched from the internet.
        </p>
        {draft && saved ? (
          <>
            <div className="dev-grid">
              <label>Power price per kWh
                <input className="input" type="number" value={draft.power} disabled={readOnly} onChange={(e) => set({ power: e.target.value })} />
              </label>
              <label>Currency
                <input className="input" value={draft.currency} disabled={readOnly} onChange={(e) => set({ currency: e.target.value })} />
              </label>
              <label>Host share per month
                <input className="input" type="number" value={draft.share} disabled={readOnly} onChange={(e) => set({ share: e.target.value })} />
              </label>
            </div>
            <p style={{ margin: 0, color: "var(--text-2)", fontSize: "var(--text-sm)" }} data-testid="cost-share-note">
              The host share is charged in full to every drive column, it is not divided between them.
            </p>
            <fieldset className="cost-settings__providers">
              <legend>Providers to compare</legend>
              {saved.availableProviders.map((p) => (
                <label key={p.id}>
                  <input type="checkbox" aria-label={p.id} checked={draft.compare.includes(p.id)} disabled={readOnly} onChange={() => toggle(p.id)} />
                  <span aria-hidden="true">{p.id}</span>
                  <span style={{ color: "var(--text-2)" }}> {p.label}</span>
                </label>
              ))}
            </fieldset>
            <label>Price file
              <input className="input input--mono" value={draft.priceFile} disabled={readOnly} onChange={(e) => set({ priceFile: e.target.value })} />
            </label>
            <p className="cost-note" data-testid="price-file-help">Leave it empty to use the shipped file. A file of your own replaces it.</p>
            <div>
              <button type="button" className="btn btn--primary" disabled={readOnly || !pending || invalid} onClick={() => void save()}>Save prices</button>
            </div>
          </>
        ) : null}
        {notConfigured ? <p style={{ margin: 0 }}>This is part of a configuration this instance has not been given yet. It becomes editable once the first backup set has been added.</p> : null}
        {done ? <p style={{ margin: 0 }} role="status">Saved. Older retnd releases refuse the storage_costs key, so take it out before you go back.</p> : null}
        {error ? <p style={{ margin: 0 }} role="alert">{error}</p> : null}
      </div>
    </section>
  );
}