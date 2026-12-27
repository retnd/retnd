import "./drives.css";
import { useEffect, useState } from "react";
import { useApi } from "@shared/api/ApiContext";
import { useMounted } from "@shared/hooks/useMounted";
import { apiErrorOf, describeFailure, isNotConfigured } from "@shared/api/failure";
import type { DriveDeviceSetting, DriveSettings, DriveSettingsPatch } from "./types";

interface DeviceDraft { path: string; type: string; ratedTbw: string; boughtFor: string; replacementPrice: string; currency: string; bought: string; lifeLimitMonths: string; watts: string }

const text = (v: number | null) => (v === null ? "" : String(v));
const num = (s: string): number | null => (s.trim() === "" ? null : Number(s));

const toDraft = (d: DriveDeviceSetting): DeviceDraft => ({
  path: d.path, type: d.type, ratedTbw: text(d.ratedTbw), boughtFor: text(d.boughtFor), replacementPrice: text(d.replacementPrice), currency: d.currency, bought: d.bought ?? "",
  lifeLimitMonths: text(d.lifeLimitMonths), watts: text(d.watts)
});
const fromDraft = (d: DeviceDraft): DriveDeviceSetting => ({
  path: d.path.trim(), type: d.type, ratedTbw: num(d.ratedTbw), boughtFor: num(d.boughtFor), replacementPrice: num(d.replacementPrice), currency: d.currency.trim(), bought: d.bought === "" ? null : d.bought,
  lifeLimitMonths: num(d.lifeLimitMonths), watts: num(d.watts)
});
const blank: DeviceDraft = { path: "", type: "", ratedTbw: "", boughtFor: "", replacementPrice: "", currency: "USD", bought: "", lifeLimitMonths: "", watts: "" };

const FIELDS: Array<[keyof DeviceDraft, string, "text" | "number" | "date"]> = [
  ["path", "path", "text"], ["ratedTbw", "rated TBW", "number"], ["replacementPrice", "replacement price", "number"], ["boughtFor", "price paid", "number"], ["currency", "currency", "text"],
  ["bought", "bought", "date"], ["lifeLimitMonths", "life limit in months", "number"], ["watts", "watts", "number"]
];

export function DriveSettingsCard({ readOnly }: { readOnly: boolean }) {
  const api = useApi();
  const mounted = useMounted();
  const [saved, setSaved] = useState<DriveSettings | null>(null);
  const [readEvery, setReadEvery] = useState("");
  const [devices, setDevices] = useState<DeviceDraft[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [notConfigured, setNotConfigured] = useState(false);

  useEffect(() => {
    let live = true;
    api.getDriveSettings().then(
      (s) => { if (live) { setSaved(s); setReadEvery(s.readEvery); setDevices(s.devices.map(toDraft)); } },
      (e: unknown) => {
        if (!live) return;
        if (isNotConfigured(apiErrorOf(e))) setNotConfigured(true);
        else setError(describeFailure(e, "could not read the drive settings").message);
      }
    );
    return () => { live = false; };
  }, [api]);

  const edit = (i: number, key: keyof DeviceDraft, value: string) => {
    setDevices((all) => all.map((d, j) => (j === i ? { ...d, [key]: value } : d)));
    setDone(false);
  };
  const pathProblem = (d: DeviceDraft) => (d.path.trim().startsWith("/dev/") ? null : "A device path starts with /dev/.");
  const numberProblem = devices.some((d) => [d.ratedTbw, d.boughtFor, d.replacementPrice, d.lifeLimitMonths, d.watts].some((v) => v !== "" && !(Number(v) >= 0)));
  const invalid = devices.some((d) => pathProblem(d) !== null) || numberProblem || readEvery.trim() === "";

  const patch = (): DriveSettingsPatch => {
    if (!saved) return {};
    const p: DriveSettingsPatch = {};
    if (readEvery !== saved.readEvery) p.readEvery = readEvery.trim();
    if (JSON.stringify(devices.map(fromDraft)) !== JSON.stringify(saved.devices)) p.devices = devices.map(fromDraft);
    return p;
  };
  const pending = Object.keys(patch()).length > 0;

  const save = async () => {
    setError(null);
    try {
      const s = await api.patchDriveSettings(patch());
      if (!mounted.current) return;
      setSaved(s); setReadEvery(s.readEvery); setDevices(s.devices.map(toDraft)); setDone(true);
    } catch (e) {
      if (mounted.current) setError(describeFailure(e, "could not save").message);
    }
  };

  return (
    <section className="card" aria-label="Drives" data-testid="drive-settings">
      <div className="card__header"><h2 className="eyebrow">Drives</h2></div>
      <div className="card__body" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <p style={{ margin: 0 }}>
          Name the drives under your backups and retnd reads their health once a day. Without devices nothing is read and nothing changes. A container also needs each device passed in, for example <span className="mono">--device /dev/nvme0</span>.
        </p>
        <p className="cost-note" data-testid="drive-price-help">
          The replacement price is what a new drive like it costs today, and the cost comparison is worked out from it. Leave it empty and the price paid is used. Without the watts, and the price per kWh under Storage prices, what a drive costs a month is unknown.
        </p>
        {saved && devices.length === 0 ? (
          <p style={{ margin: 0 }} data-testid="drive-settings-off">Drives stay off until you add a device.</p>
        ) : null}
        {saved ? (
          <>
            <label style={{ display: "flex", flexDirection: "column", gap: 4, maxWidth: 160 }}>
              Read every
              <input className="input input--mono" value={readEvery} disabled={readOnly} onChange={(e) => { setReadEvery(e.target.value); setDone(false); }} />
            </label>
            {devices.map((d, i) => (
              <div className="dev-grid" key={i}>
                {FIELDS.map(([key, label, type]) => (
                  <label key={key}>
                    {label}
                    <input
                      className="input" type={type} aria-label={"Device " + (i + 1) + " " + label} value={d[key]} disabled={readOnly}
                      aria-invalid={key === "path" && pathProblem(d) !== null}
                      onChange={(e) => edit(i, key, e.target.value)}
                    />
                  </label>
                ))}
                {pathProblem(d) ? <span style={{ gridColumn: "1 / -1", fontSize: 13 }}>{pathProblem(d)}</span> : null}
                <button type="button" className="btn btn--quiet" aria-label={"Remove device " + (i + 1)} disabled={readOnly} onClick={() => { setDevices((all) => all.filter((_, j) => j !== i)); setDone(false); }}>
                  Remove
                </button>
              </div>
            ))}
            <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <button type="button" className="btn" disabled={readOnly} onClick={() => { setDevices((all) => [...all, blank]); setDone(false); }}>Add a device</button>
              <button type="button" className="btn btn--primary" disabled={readOnly || !pending || invalid} onClick={() => void save()}>Save drives</button>
            </div>
          </>
        ) : null}
        {notConfigured ? <p style={{ margin: 0 }}>This is part of a configuration this instance has not been given yet. It becomes editable once the first backup set has been added.</p> : null}
        {done ? <p style={{ margin: 0 }} role="status">Saved. Older retnd releases refuse the drives key, so take it out before you go back.</p> : null}
        {error ? <p style={{ margin: 0 }} role="alert">{error}</p> : null}
      </div>
    </section>
  );
}