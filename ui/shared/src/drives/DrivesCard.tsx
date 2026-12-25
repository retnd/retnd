import "./drives.css";
import { Link } from "react-router-dom";
import { useApi } from "@shared/api/ApiContext";
import { useAsync } from "@shared/hooks/useAsync";
import { describeFailure, isNothingThereYet } from "@shared/api/failure";
import {
  basisSentence, driveKindLabel, formatCount, formatSize, formatTerabytes, formatYearsLeft, MISSING, ratesLine, readingAgeLine, retndTotalsLine, ratingSentence,
  workloadSentence, yearsLeftReasonSentence
} from "./driveText";
import type { DriveMissing, DriveReading } from "./types";

function MissingNote({ items }: { items: DriveMissing[] }) {
  return (
    <p className="drive__missing" data-testid="drive-missing">
      {items.map((m) => (
        <span key={m.what} style={{ display: "block" }}>
          <b>{m.what}: {MISSING}.</b> {m.why}
          {m.allow ? <> To allow it: {m.allow}</> : null}
        </span>
      ))}
    </p>
  );
}

function Drive({ d, readAt, lastGoodReadAt }: { d: DriveReading; readAt: string | null; lastGoodReadAt: string | null | undefined }) {
  const unavailable = d.kind === "virtual" || d.kind === "network";
  const reading = unavailable || lastGoodReadAt === undefined ? null : readingAgeLine(readAt, lastGoodReadAt);
  const hasTotals = d.readBytes !== null || d.writtenBytes !== null;
  return (
    <article className="drive" data-testid={"drive-" + d.id} aria-label={d.model}>
      <div className="drive__head">
        <span className="drive__model">{d.model}</span>
        <span className="drive__kind">{driveKindLabel(d.kind)}</span>
        <span className="drive__kind">{formatSize(d.sizeBytes)}</span>
        <span className="drive__path">{d.path}</span>
      </div>
      {d.sets.length > 0 ? <p className="drive__note">Holds: {d.sets.join(", ")}</p> : null}
      {d.warnings.map((w) => (
        <p key={w.code} className={"drive__warning" + (d.health === "failing" ? " drive__warning--failing" : "")} role="status" data-testid={"drive-warning-" + d.id}>{w.message}</p>
      ))}
      {reading ? (
        <p
          className={reading.failed ? "drive__warning" : "drive__note"}
          role={reading.failed ? "status" : undefined}
          title={lastGoodReadAt ?? undefined}
          data-testid="drive-reading-age"
        >
          {reading.text}
        </p>
      ) : null}
      {unavailable ? <p className="drive__note">Health, wear and years left: not available for a {d.kind === "virtual" ? "virtual disk" : "network share"}.</p> : null}
      {!unavailable ? (
        <ul className="drive__facts">
          <li>{d.readBytes === null ? "Read: " + MISSING : formatTerabytes(d.readBytes) + " read"}</li>
          <li>{d.writtenBytes === null ? "Written: " + MISSING : formatTerabytes(d.writtenBytes) + " written"}</li>
          {hasTotals ? <li>{formatCount(d.readOps)} read operations, {formatCount(d.writeOps)} write operations</li> : null}
          <li>Wear {d.wearPercent === null ? MISSING : d.wearPercent + "%"}</li>
          <li>{d.powerOnDays === null ? "Age " + MISSING : d.powerOnDays.toLocaleString("en-US") + " days powered on"}</li>
          <li>{d.temperatureC === null ? "Temperature " + MISSING : d.temperatureC + " °C"}</li>
          <li>Health: {d.health === "unknown" ? MISSING : d.health}</li>
        </ul>
      ) : null}
      {d.rates ? <p className="drive__note" data-testid="drive-rates">{ratesLine(d.rates)}</p> : null}
      {d.kind === "virtual" || d.kind === "network" ? null : <p className="drive__note" data-testid="drive-retnd-totals">{retndTotalsLine(d)}</p>}
      {d.yearsLeft ? (
        <div>
          <div className="drive__years-label">Years left</div>
          <div className="drive__years" data-testid="drive-years">{formatYearsLeft(d.yearsLeft)}</div>
          <p className="drive__note" data-testid="drive-basis">{basisSentence(d.yearsLeft.basis)} Built from {d.yearsLeft.weeks} full {d.yearsLeft.weeks === 1 ? "week" : "weeks"}.</p>
          {d.ratingTbw !== null ? <p className="drive__note">{ratingSentence(d.ratingTbw, d.ratingSource, d.ratingSourceUrl)}</p> : null}
        </div>
      ) : null}
      {!d.yearsLeft && yearsLeftReasonSentence(d.yearsLeftReason) ? (
        <p className="drive__note" data-testid="drive-years-missing">{yearsLeftReasonSentence(d.yearsLeftReason)}</p>
      ) : null}
      {d.workload ? (
        <div>
          <div className="drive__years-label">Yearly workload</div>
          <p className="drive__note" data-testid="drive-workload">{workloadSentence(d.workload)}</p>
        </div>
      ) : null}
      {d.missing.length > 0 ? <MissingNote items={d.missing} /> : null}
    </article>
  );
}

export function DrivesCard() {
  const api = useApi();
  const report = useAsync(() => api.getDrives(), [api]);
  if (isNothingThereYet(report.error)) return null;
  const readAt = report.data?.readAt ?? null;
  const lastGoodReadAt = report.data?.lastGoodReadAt;
  return (
    <section className="card" aria-label="Drives" data-testid="drives-card">
      <div className="card__header">
        <h2 className="eyebrow">Drives</h2>
      </div>
      <div className="card__body" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        {report.error ? <p style={{ margin: 0 }}>{describeFailure(report.error, "could not read the drives").message}</p> : null}
        {report.data && !report.data.enabled ? (
          <div data-testid="drives-off">
            <p style={{ margin: 0 }}>Drives are not switched on, so retnd says nothing about the hardware under your backups.</p>
            {report.data.missing.map((m) => (
              <p key={m.what} className="drive__note">{m.allow}</p>
            ))}
          </div>
        ) : null}
        {report.data?.enabled && report.data.reader === "none" ? (
          <p className="drive__note" data-testid="drives-smartctl">
            There are no readings because smartctl is not available to retnd here. Give it a smartctl on the path or a report file the host writes, and pass the devices in. The two ways are in <span className="mono">docs/drive-life.md</span>.
          </p>
        ) : null}
        {report.data?.enabled ? (
          <>
            {report.data.missing.length > 0 ? <MissingNote items={report.data.missing} /> : null}
            <div className="drives-grid">{report.data.drives.map((d) => <Drive key={d.id} d={d} readAt={readAt} lastGoodReadAt={lastGoodReadAt} />)}</div>
          </>
        ) : null}
        <p style={{ margin: 0 }}>
          <Link className="alink" to="/storage-costs">Compare with storage prices</Link>
        </p>
      </div>
    </section>
  );
}