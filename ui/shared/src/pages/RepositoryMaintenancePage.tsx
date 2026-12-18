import { useState } from "react";
import { useMounted } from "@shared/hooks/useMounted";
import { useApi } from "@shared/api/ApiContext";
import { apiErrorOf, describeFailure, isEngineOff, isNothingThereYet, nothingThereYetCopy } from "@shared/api/failure";
import { Banner } from "@shared/components/Banner";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { Cell, CellGrid, Note, Row, Rows } from "@shared/components/Definitions";
import { EmptyState, ErrorState } from "@shared/components/EmptyState";
import { EngineOffNotice } from "@shared/components/EngineOffNotice";
import { PageHeader } from "@shared/components/PageHeader";
import { StatusBadge } from "@shared/components/StatusBadge";
import { useAsync } from "@shared/hooks/useAsync";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import { loadRepositoryFleet } from "@shared/pages/repositoryFleet";
import { repositoryMaintenanceRunCommand } from "@shared/pages/repositoryCommands";
import type { DomainRecord } from "@shared/pages/repositoryFleet";
import type { RepositoryMaintenance, RepositoryMaintenanceRun } from "@shared/types/snapshot";
import { bytes, relativeAge, stamp } from "@shared/utilities/format";

type Mode = "quick" | "full";

type Outcome =
  | { kind: "ran"; run: RepositoryMaintenanceRun }
  | { kind: "refused"; message: string; code: string };

function size(n: number): string {
  return bytes(n).replace(".0 ", " ");
}

function took(ms: number | null): string {
  if (ms === null) return "";
  if (ms < 60_000) return (Math.round(ms / 100) / 10).toString() + " s";
  const minutes = Math.floor(ms / 60_000);
  return minutes + " min " + Math.round((ms % 60_000) / 1000) + " s";
}

export function RepositoryMaintenancePage() {
  const api = useApi();
  const maintenance = useAsync(() => loadRepositoryFleet(api), [api]);
  const self = useAsync(() => api.getVersion().then((v) => v.deploymentId ?? ""), [api]);

  const domains = maintenance.data?.domains ?? [];

  const header = (
    <PageHeader
      title="Repository maintenance"
      subtitle="Compaction and reclamation, per domain. One instance owns each."
      actions={<button className="btn" onClick={maintenance.reload}>Re-read</button>}
    />
  );

  if (maintenance.error && isEngineOff(maintenance.error))
    return (
      <>
        {header}
        <EngineOffNotice reason={maintenance.error.message} />
      </>
    );

  if (maintenance.error && isNothingThereYet(maintenance.error))
    return (
      <>
        {header}
        <EmptyState title="No repository domain yet">{nothingThereYetCopy()}</EmptyState>
      </>
    );

  if (maintenance.error)
    return (
      <>
        {header}
        <ErrorState
          message={maintenance.error.message}
          correlationId={maintenance.error.correlationId}
          onRetry={maintenance.reload}
        />
      </>
    );

  return (
    <>
      {header}

      <Banner tone="info" dismissible={false}>
        <span style={{ fontSize: 13 }}>
          {"Maintenance never touches a snapshot retnd wrote: every one of them is pinned, and " +
            "only retention removes them. What it removes is content nothing references any more."}
        </span>
      </Banner>

      {maintenance.data !== null && domains.length === 0 ? (
        <EmptyState title="No repository domains are declared">
          {"Maintenance is per repository domain, and none is declared on this deployment yet."}
        </EmptyState>
      ) : null}

      {domains.map((domain) => (
        <DomainCard key={domain.health.domain} state={domain} selfId={self.data} />
      ))}
    </>
  );
}

function DomainCard({ state, selfId }: { state: DomainRecord; selfId: string | null }) {
  const api = useApi();
  const mountedRef = useMounted();
  const domain = state.health.domain;
  const [fresh, setFresh] = useState<RepositoryMaintenance | null>(null);
  const [running, setRunning] = useState<Mode | null>(null);
  const [confirming, setConfirming] = useState<Mode | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const record = fresh ?? state.maintenance;

  const unclaimed = record !== null && record.owner === "";
  const elsewhere = record !== null && !unclaimed && selfId !== null && selfId !== "" && record.owner !== selfId;
  const disabled = running !== null || selfId === null || elsewhere;

  const run = (mode: Mode) => {
    setConfirming(null);
    setRunning(mode);
    setOutcome(null);
    api.runRepositoryMaintenance(domain, mode === "full").then(
      (result) => {
        if (!mountedRef.current) return;
        setRunning(null);
        setFresh(result.maintenance);
        setOutcome({ kind: "ran", run: result });
      },
      (e: unknown) => {
        if (!mountedRef.current) return;
        setRunning(null);
        setOutcome({
          kind: "refused",
          message: describeFailure(e, "The window could not be started.").message,
          code: apiErrorOf(e)?.code ?? ""
        });
      }
    );
  };

  const press = (mode: Mode) => {
    if (mode === "full" || unclaimed) setConfirming(mode);
    else run(mode);
  };

  return (
    <section className="card">
      <div
        className="card__header"
        style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}
      >
        <InfoTooltip id="repositories.maintenance-owner">
          <h2 className="eyebrow mono">{domain}</h2>
        </InfoTooltip>
        {record === null ? null : <ScheduleBadge record={record} />}
      </div>
      <div className="card__body">
        {record === null ? (
          <ErrorState
            message={state.maintenanceError?.message ?? "This domain's maintenance record could not be read."}
            remediation={state.maintenanceError?.remediation}
            correlationId={state.maintenanceError?.correlationId}
          />
        ) : (
          <>
            <CellGrid min={185}>
              <Cell
                label="Owner"
                wire="owner"
                mono={record.owner !== ""}
                value={record.owner === "" ? "nobody has claimed it" : record.owner}
              />
              <Cell
                label="Last quick"
                wire="last_quick_at"
                value={record.lastQuickAt === null ? "never" : relativeAge(record.lastQuickAt)}
              />
              <Cell
                label="Last full"
                wire="last_full_at"
                value={record.lastFullAt === null ? "never" : relativeAge(record.lastFullAt)}
              />
              <Cell
                label="Next eligible"
                wire="next_eligible_at"
                value={record.nextEligibleAt === null ? "not scheduled" : stamp(record.nextEligibleAt)}
              />
              <Cell
                label="Reclaimed, last full"
                wire="reclaimed_bytes"
                value={bytes(record.reclaimedBytes)}
              />
            </CellGrid>
            <div style={{ marginTop: 14 }}>
              <Rows>
                <Row
                  label="Schedule"
                  wire="scheduled"
                  value={
                    <span data-testid="maintenance-schedule">
                      {record.scheduled
                        ? "Quick hourly and full daily, run by the daemon of the deployment that owns it"
                        : "Off (repository_maintenance.enabled): nothing runs unless somebody presses Run now here or runs it from a terminal"}
                    </span>
                  }
                />
                <Row
                  label="Due"
                  wire="due"
                  value={
                    record.due
                      ? (record.dueMode === "" ? "Yes" : "Yes \u2014 " + record.dueMode) +
                        (record.dueReason === "" ? "" : ": " + record.dueReason)
                      : "No \u2014 nothing is owed before the next eligible time"
                  }
                />
                <Row
                  label="Runs"
                  wire="runs"
                  mono
                  value={
                    record.runs.toLocaleString() +
                    " \u00b7 " +
                    record.failures.toLocaleString() +
                    (record.failures === 1 ? " failure" : " failures")
                  }
                />
              </Rows>
            </div>

            <div style={{ marginTop: 14, display: "flex", gap: 9, flexWrap: "wrap" }}>
              <InfoTooltip id="repositories.maintenance-run-quick">
                <button className="btn" disabled={disabled} onClick={() => press("quick")}>
                  {running === "quick" ? "Running\u2026" : "Run quick now"}
                </button>
              </InfoTooltip>
              <InfoTooltip id="repositories.maintenance-run-full">
                <button className="btn" disabled={disabled} onClick={() => press("full")}>
                  {running === "full" ? "Running\u2026" : "Run full now\u2026"}
                </button>
              </InfoTooltip>
            </div>
            {elsewhere ? (
              <p data-testid="maintenance-owner-reason" style={{ margin: "10px 0 0", fontSize: "var(--text-sm)", color: "var(--text-2)" }}>
                {"Owned by another deployment " + record.owner.slice(0, 8) +
                  ". A run from this deployment would be refused before the repository is opened."}
              </p>
            ) : null}
            {unclaimed ? (
              <p data-testid="maintenance-claim" style={{ margin: "10px 0 0", fontSize: "var(--text-sm)", color: "var(--text-2)" }}>
                {"Nobody owns this domain yet: running a window makes this deployment its owner."}
              </p>
            ) : null}
            <div style={{ marginTop: 10 }}>
              <CommandEcho
                label="The same from a terminal"
                commands={[repositoryMaintenanceRunCommand(domain, false)]}
              />
            </div>

            {outcome === null ? null : (
              <div data-testid="maintenance-result" style={{ marginTop: 12 }}>
                <ResultNotice outcome={outcome} />
              </div>
            )}

            {record.owner === "" ? (
              <div style={{ marginTop: 12 }}>
                <Note>
                  {"Nobody owns this domain, so nothing is maintaining it. Snapshots are still " +
                    "written and still restorable; content nothing references is never " +
                    "reclaimed until an instance claims maintenance."}
                </Note>
              </div>
            ) : (
              <div style={{ marginTop: 12 }}>
                <Note>
                  {"Only " + record.owner + " compacts and reclaims this domain. Another " +
                    "instance reads and writes snapshots here and will not maintain it, so a " +
                    "domain whose owner is switched off stops being maintained until ownership " +
                    "is transferred."}
                </Note>
              </div>
            )}
          </>
        )}
      </div>

      <ConfirmationDialog
        open={confirming !== null}
        eyebrow={confirming === "full" ? "The window that reclaims space" : "Runs at once"}
        title={"Run a " + (confirming ?? "quick") + " maintenance window on " + domain}
        confirmLabel={confirming === "full" ? "Run full window" : "Run quick window"}
        onCancel={() => setConfirming(null)}
        onConfirm={() => confirming !== null && run(confirming)}
      >
        {confirming === "full" ? (
          <p style={{ margin: 0 }}>
            {"A full window lists the whole repository, so it takes the longest, and it is the one that reclaims space. " +
              "It runs only at the engine's own safety margins; there is no field that shortens one."}
          </p>
        ) : (
          <p style={{ margin: 0 }}>
            {"A quick window runs only at the engine's own safety margins; there is no field that shortens one."}
          </p>
        )}
        {unclaimed ? (
          <p style={{ margin: 0 }}>
            {"Nobody owns " + domain + " yet, so running a window makes this deployment the owner, and ownership moves only by transfer after that (ADR 0017)."}
          </p>
        ) : null}
        <CommandEcho
          label="The same from a terminal"
          commands={[repositoryMaintenanceRunCommand(domain, confirming === "full")]}
        />
      </ConfirmationDialog>
    </section>
  );
}

function ResultNotice({ outcome }: { outcome: Outcome }) {
  if (outcome.kind === "refused")
    return (
      <Banner tone="danger" role="alert" dismissible={false}>
        <span style={{ fontSize: 13 }}>
          {outcome.message + (outcome.code === "" ? "" : " (" + outcome.code + ")")}
        </span>
      </Banner>
    );
  const run = outcome.run;
  const label = run.mode === "full" ? "Full" : "Quick";
  if (run.failed)
    return (
      <Banner tone="danger" role="alert" dismissible={false}>
        <span style={{ fontSize: 13 }}>
          {"The window failed" + (run.reason === "" ? "" : " (" + run.reason + ")") +
            ", and a failed window deletes nothing and touches no snapshot."}
        </span>
      </Banner>
    );
  const before = run.physicalBytesBefore;
  const after = run.physicalBytesAfter;
  return (
    <Banner tone="ok" role="status" dismissible={false}>
      <span style={{ fontSize: 13 }}>
        {label + " window finished, took " + took(run.durationMs) + "."}
        {before !== null && after !== null
          ? " Storage before " + size(before) + ", after " + size(after) +
            (run.reclaimedBytes >= 0
              ? ", reclaimed " + size(run.reclaimedBytes) + "."
              : ". Storage grew by " + size(-run.reclaimedBytes) + ", because a backup ran during the window.")
          : ""}
      </span>
    </Banner>
  );
}

function ScheduleBadge({ record }: { record: RepositoryMaintenance }) {
  if (record.failing)
    return <StatusBadge tone="danger" icon="failure">Failing</StatusBadge>;
  if (record.overdue)
    return <StatusBadge tone="warn" icon="warning">Overdue</StatusBadge>;
  if (record.due)
    return <StatusBadge tone="accent" icon="status-active">Due</StatusBadge>;
  return <StatusBadge tone="ok" icon="status-active">On schedule</StatusBadge>;
}
