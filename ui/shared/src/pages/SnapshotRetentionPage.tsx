import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";

import { useApi } from "@shared/api/ApiContext";
import { RetndError } from "@shared/api/contracts";
import { apiErrorOf, describeFailure, isEngineOff } from "@shared/api/failure";
import { Banner } from "@shared/components/Banner";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { Note } from "@shared/components/Definitions";
import { EmptyState, ErrorState } from "@shared/components/EmptyState";
import { EngineOffNotice } from "@shared/components/EngineOffNotice";
import { Acknowledgement } from "@shared/components/Acknowledgement";
import { GateNotice } from "@shared/components/GateNotice";
import { PageHeader } from "@shared/components/PageHeader";
import { RetentionTierBadges } from "@shared/components/RetentionBadge";
import { DisplacedBy, RetentionSlots } from "@shared/components/RetentionSlots";
import { StatusBadge } from "@shared/components/StatusBadge";
import { useAsync } from "@shared/hooks/useAsync";
import { useDestructiveGate } from "@shared/hooks/useDestructiveGate";
import { useMounted } from "@shared/hooks/useMounted";
import { useSnapshotOperation } from "@shared/hooks/useSnapshotOperation";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { snapshotRetentionApplyCommand } from "@shared/pages/snapshotCommands";
import { followRetentionApply } from "@shared/pages/followRetentionApply";
import { snapshotApplyOutcome } from "@shared/pages/snapshotApplyOutcome";
import type { SnapshotHold, SnapshotRetentionPreview, SnapshotRetentionVerdict } from "@shared/types/snapshot";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import { relativeAge, stamp } from "@shared/utilities/format";
import { backupSetPath, snapshotsPath } from "@shared/utilities/routes";
import { snapshotTierSelections, unplacedSelections } from "@shared/pages/snapshotPresentation";

type ApplyOutcome =
  | { kind: "stale" }
  | { kind: "busy"; message?: string }
  | { kind: "failed"; message: string }
  | null;

function plural(count: number, word: string): string {
  return count + " " + word + (count === 1 ? "" : "s");
}

function StorageSentence() {
  return (
    <span>
      {"Storage comes back later: "}
      <Link to="/repositories/maintenance">maintenance</Link>
      {" reclaims it over several daily windows, so the space does not free at once."}
    </span>
  );
}

function heldOf(result: SnapshotRetentionPreview): number {
  return result.heldCount ?? result.verdicts.filter((v) => v.action === "REFUSE" && v.holdReason).length;
}

export function SnapshotRetentionPage({ readOnly }: { readOnly: boolean }) {
  const api = useApi();
  const navigate = useNavigate();
  const params = useParams();
  const source = params.source ?? "";
  const set = params.set ?? "";
  const setId = source + "/" + set;
  const gate = useDestructiveGate();
  const mountedRef = useMounted();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 15_000);
    return () => clearInterval(id);
  }, []);

  const preview = useAsync(() => api.getSnapshotRetention(source, set), [api, source, set]);
  const holds = useAsync(() => api.listSnapshotHolds(source, set), [api, source, set]);
  const hold = useSnapshotOperation("Could not place the hold.");
  const release = useSnapshotOperation("Could not release the hold.");

  const [holding, setHolding] = useState<SnapshotRetentionVerdict | null>(null);
  const [holdReason, setHoldReason] = useState("");
  const [releasing, setReleasing] = useState<SnapshotHold | null>(null);
  const [releaseAcknowledged, setReleaseAcknowledged] = useState(false);
  const [applying, setApplying] = useState(false);
  const [applyAcknowledged, setApplyAcknowledged] = useState(false);
  const [applyBusy, setApplyBusy] = useState(false);
  const [applyOutcome, setApplyOutcome] = useState<ApplyOutcome>(null);
  const [applied, setApplied] = useState<{ planId: string; deleted: number; held: number; sentence: string; operationId: string } | null>(null);
  const [spent, setSpent] = useState<{ planId: string; why: "applied" | "refused" } | null>(null);
  const [reading, setReading] = useState<string | null>(null);
  const [held, setHeld] = useState<string | null>(null);
  const [failedAfter, setFailedAfter] = useState<{ message: string; remediation?: string } | null>(null);

  const reloadBoth = () => {
    preview.reload();
    holds.reload();
  };

  const closeApply = () => {
    setApplying(false);
    setApplyAcknowledged(false);
    setApplyOutcome(null);
  };

  const verdicts = preview.data?.verdicts ?? [];
  const slots = preview.data?.slots ?? [];
  const activeHolds = (holds.data ?? []).filter((h) => h.active);
  const doomed = verdicts.filter((v) => v.action === "DELETE");
  const keeping = verdicts.filter((v) => v.action === "KEEP");
  const refused = verdicts.filter((v) => v.action === "REFUSE");
  const planId = preview.data?.planId;
  const expiresAt = preview.data?.expiresAt;
  const expired = expiresAt !== undefined && new Date(expiresAt).getTime() <= now;
  const disabledReason =
    planId === undefined
      ? null
      : spent !== null && spent.planId === planId
        ? "This plan was " + spent.why + ", preview again"
        : doomed.length === 0
          ? "This plan deletes nothing"
          : expired
            ? "This plan has expired, preview again"
            : null;
  const applyDisabled = readOnly || applyBusy || gate.state === "shut" || planId === undefined || disabledReason !== null;

  const header = (
    <PageHeader
      back={{ label: "Back to " + setId, onClick: () => navigate(backupSetPath(source, set)) }}
      title="Snapshot retention"
      subtitle={
        preview.data === null
          ? setId
          : setId +
            " \u00b7 what the next pass would do, generated " +
            relativeAge(preview.data.generatedAt) +
            (applied === null ? " \u00b7 nothing here has run" : "")
      }
      actions={
        <>
          <button className="btn" onClick={() => navigate(snapshotsPath(source, set))}>
            Snapshots
          </button>
          <button className="btn" onClick={reloadBoth}>Preview again</button>
          {planId === undefined ? null : (
            <InfoTooltip id="retention.snapshot.apply" alignEnd>
              <button
                className="btn btn--destructive"
                disabled={applyDisabled}
                onClick={() => {
                  setApplyAcknowledged(false);
                  setApplyOutcome(null);
                  setApplying(true);
                }}
              >
                {"Apply plan\u2026"}
              </button>
            </InfoTooltip>
          )}
        </>
      }
    />
  );

  if (preview.error?.code === "BACKUP_SET_NOT_INCREMENTAL")
    return (
      <>
        {header}
        <EmptyState title="This backup set has no snapshot retention">
          {setId + " stores whole artifacts, so its retention is the artifact chain on the set's " +
            "own page. Snapshot retention belongs to the incremental engine."}
        </EmptyState>
      </>
    );

  if (isEngineOff(preview.error))
    return (
      <>
        {header}
        <EngineOffNotice reason={preview.error?.message ?? ""} />
      </>
    );

  if (preview.error)
    return (
      <>
        {header}
        <ErrorState
          message={preview.error.message}
          correlationId={preview.error.correlationId}
          onRetry={reloadBoth}
        />
      </>
    );

  const runApply = () => {
    if (planId === undefined) return;
    setApplyBusy(true);
    setHeld(null);
    setFailedAfter(null);
    let followed = false;
    api
      .applySnapshotRetention(source, set, planId)
      .then(async (result) => {
        if (result.running && result.operationId) {
          followed = true;
          if (mountedRef.current) {
            closeApply();
            setReading(result.restorePointRead ?? "");
          }
          const finished = await followRetentionApply(api, result.operationId, () => mountedRef.current);
          const outcome = snapshotApplyOutcome(finished?.result);
          if (outcome !== null)
            return {
              ...result,
              deleteCount: outcome.deleted,
              heldCount: outcome.held,
              restorePointRead: outcome.restorePointRead ?? result.restorePointRead,
              ...(outcome.heldReason ? { heldReason: outcome.heldReason } : {})
            };
        }
        return result;
      })
      .then(
      (result) => {
        if (!mountedRef.current) return;
        setApplyBusy(false);
        setReading(null);
        closeApply();
        setSpent({ planId, why: "applied" });
        if (result.deleteCount === 0 && (result.heldReason || result.restorePointRead)) {
          setHeld(result.heldReason ?? result.restorePointRead ?? "");
        } else {
          setApplied({
            planId: result.planId ?? planId,
            deleted: result.deleteCount ?? doomed.length,
            held: heldOf(result),
            sentence: heldOf(result) > 0 ? result.restorePointRead ?? "" : "",
            operationId: result.operationId ?? ""
          });
        }
        reloadBoth();
      },
      (e: unknown) => {
        if (!mountedRef.current) return;
        setApplyBusy(false);
        setReading(null);
        const code = apiErrorOf(e)?.code;
        const busyCode = code === "RETENTION_APPLY_BUSY" || code === "RETENTION_READ_STILL_RUNNING";
        if (code === "RETENTION_PLAN_STALE" || busyCode) setSpent({ planId, why: "refused" });
        if (followed && code !== "RETENTION_PLAN_STALE" && !busyCode) {
          setSpent({ planId, why: "refused" });
          setFailedAfter(
            e instanceof RetndError
              ? { message: e.message, ...(e.api.remediation ? { remediation: e.api.remediation } : {}) }
              : { message: describeFailure(e, "The apply failed after it was accepted.").message }
          );
          return;
        }
        setApplyOutcome(
          code === "RETENTION_PLAN_STALE"
            ? { kind: "stale" }
            : code === "RETENTION_READ_STILL_RUNNING"
              ? { kind: "busy", message: apiErrorOf(e)?.message }
              : code === "RETENTION_APPLY_BUSY"
                ? { kind: "busy" }
                : { kind: "failed", message: describeFailure(e, "Could not apply the plan.").message }
        );
      }
    );
  };

  return (
    <>
      {header}

      <GateNotice
        gate={gate}
        headline="Applying a retention plan is refused over HTTP on this deployment"
        command={snapshotRetentionApplyCommand(setId)}
      />

      {reading === null ? null : (
        <div data-testid="apply-reading" style={{ marginBottom: 14 }}>
          <Banner tone="info" role="status" dismissible={false} style={{ fontSize: "var(--text-sm)" }}>
            {(reading ? reading + " " : "") +
              "Nothing is deleted until that read is done. It keeps going if you leave this page, and backups are not held up meanwhile."}
          </Banner>
        </div>
      )}

      {failedAfter === null ? null : (
        <div data-testid="apply-failed" style={{ marginBottom: 14 }}>
          <Banner tone="danger" role="alert" dismissible={false} style={{ fontSize: "var(--text-sm)" }}>
            {failedAfter.message + (failedAfter.remediation ? " " + failedAfter.remediation : "")}
          </Banner>
        </div>
      )}

      {held === null ? null : (
        <div data-testid="apply-held" style={{ marginBottom: 14 }}>
          <Banner tone="warn" role="status" dismissible={false} style={{ fontSize: "var(--text-sm)" }}>
            {"Nothing was deleted. " + held}
          </Banner>
        </div>
      )}

      {applyOutcome?.kind === "stale" && applying === false ? (
        <div data-testid="apply-stale" style={{ marginBottom: 14 }}>
          <Banner tone="warn" role="status" dismissible={false} style={{ fontSize: "var(--text-sm)" }}>
            {"The backup set changed while its restore point was being read, so nothing was deleted. Preview again before continuing."}
          </Banner>
        </div>
      ) : null}

      {applied === null ? null : (
        <div data-testid="apply-result" style={{ marginBottom: 14 }}>
          <Banner tone="ok" role="status" dismissible={false} style={{ flexDirection: "column", alignItems: "stretch", gap: 6 }}>
            <div style={{ fontWeight: 600, fontSize: 13.5 }}>
              {"Plan " + applied.planId + " applied: " + plural(applied.deleted, "snapshot") + " deleted" + (applied.held > 0 ? ", " + applied.held + " held" : "")}
            </div>
            {applied.sentence ? <div style={{ fontSize: "var(--text-sm)" }}>{applied.sentence}</div> : null}
            <div style={{ fontSize: "var(--text-sm)" }}>
              {"Recorded as operation "}
              <Link to="/activity" className="mono">{applied.operationId}</Link>
              {"."}
            </div>
            <div style={{ fontSize: "var(--text-sm)" }}>
              <StorageSentence />
            </div>
          </Banner>
        </div>
      )}

      {[hold.failure, release.failure].map((failure, index) =>
        failure ? (
          <div key={index} style={{ marginBottom: 14 }}>
            <ErrorState
              message={failure.message}
              remediation={failure.remediation}
              correlationId={failure.correlationId}
              detail={failure.detail}
            />
          </div>
        ) : null
      )}

      {planId === undefined ? null : (
        <section className="card" data-testid="retention-plan">
          <div className="card__header">
            <h2 className="eyebrow">The plan</h2>
          </div>
          <div className="card__body">
            <div style={{ display: "flex", gap: "6px 22px", flexWrap: "wrap", fontSize: "var(--text-sm)", alignItems: "baseline" }}>
              <span>
                <span style={{ color: "var(--text-2)" }}>{"Plan "}</span>
                <span className="mono" data-testid="plan-id">{planId}</span>
              </span>
              <span data-testid="plan-expires" style={{ color: "var(--text-2)" }}>
                {(expired ? "Expired " : "Expires ") + (expiresAt ? stamp(expiresAt) : "")}
              </span>
              <span data-testid="plan-deletes" style={{ fontWeight: 600 }}>{doomed.length + " to delete"}</span>
              <span data-testid="plan-keeps">{keeping.length + " to keep"}</span>
              <span data-testid="plan-refuses">{refused.length + " refused"}</span>
            </div>
            {preview.data?.restorePointRead ? (
              <p data-testid="restore-point-read" style={{ margin: "10px 0 0", fontSize: "var(--text-sm)", color: "var(--text-2)" }}>
                {preview.data.restorePointRead}
              </p>
            ) : null}
            {disabledReason === null ? null : (
              <p data-testid="apply-disabled-reason" style={{ margin: "10px 0 0", fontSize: "var(--text-sm)", color: "var(--text-2)" }}>
                {disabledReason}
              </p>
            )}
          </div>
        </section>
      )}

      {slots.length > 0 ? (
        <section className="card">
          <div className="card__header">
            <h2 className="eyebrow">Slots</h2>
          </div>
          <div className="card__body">
            <RetentionSlots tiers={slots} />
          </div>
        </section>
      ) : null}

      <section className="card">
        <div className="card__header">
          <h2 className="eyebrow">What the next pass would do</h2>
        </div>
        {verdicts.length === 0 ? (
          <div className="card__body">
            <Note>
              {"No snapshot has a verdict yet. A verdict appears once there is a snapshot for a " +
                "retention pass to have an opinion about."}
            </Note>
          </div>
        ) : (
          <>
            <div className="table-scroll">
              <table className="table" style={{ minWidth: 940 }}>
                <thead>
                  <tr>
                    <th scope="col">Taken</th>
                    <th scope="col">Snapshot</th>
                    <th scope="col">Action</th>
                    <th scope="col">Kept by</th>
                    <th scope="col">Why</th>
                    <th scope="col" style={{ textAlign: "right" }}>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {verdicts.map((verdict) => (
                    <tr key={verdict.runId}>
                      <td className="mono">{stamp(verdict.startedAt)}</td>
                      <td className="mono" style={{ fontSize: "var(--text-sm)" }}>
                        {verdict.snapshotId ?? (
                          <span style={{ color: "var(--text-3)" }}>no manifest committed</span>
                        )}
                      </td>
                      <td><ActionBadge verdict={verdict} /></td>
                      <td>
                        <div style={{ display: "flex", flexDirection: "column", gap: 5, alignItems: "flex-start" }}>
                          {verdict.tiers.length > 0 || verdict.holdReason === null ? (
                            <RetentionTierBadges tiers={snapshotTierSelections(verdict.tiers)} />
                          ) : null}
                          {verdict.holdReason ? (
                            <StatusBadge tone="accent" icon="quarantine">
                              {"Hold: " + verdict.holdReason}
                            </StatusBadge>
                          ) : null}
                          {unplacedSelections(verdict.tiers).map((named) => (
                            <span
                              key={named}
                              className="mono"
                              style={{ fontSize: "var(--text-xs)", color: "var(--text-3)" }}
                            >
                              {"selected by " + named}
                            </span>
                          ))}
                        </div>
                      </td>
                      <td style={{ fontSize: 13, color: "var(--text-2)" }}>
                        {verdict.reason}
                        {verdict.displacedBy ? (
                          <div>
                            <DisplacedBy backup={verdict.displacedBy} />
                          </div>
                        ) : null}
                      </td>
                      <td>
                        <div style={{ display: "flex", gap: 6, justifyContent: "flex-end" }}>
                          <button
                            className="btn btn--sm"
                            aria-label={"Place a hold on " + verdict.runId}
                            disabled={readOnly || hold.busy || !hold.ready}
                            onClick={() => {
                              setHoldReason("");
                              setHolding(verdict);
                            }}
                          >
                            {"Hold\u2026"}
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div style={{ padding: "0 18px 16px" }}>
              <Note>
                {"A verdict names what selected the snapshot, or what protects it. \u201cDelete\u201d " +
                  "here is a projection: nothing is removed until somebody applies a plan, " +
                  "and a hold placed before then changes the answer."}
              </Note>
            </div>
          </>
        )}
      </section>

      <section className="card">
        <div className="card__header">
          <h2 className="eyebrow">Holds</h2>
        </div>
        {holds.error ? (
          <div className="card__body">
            <ErrorState
              message={holds.error.message}
              correlationId={holds.error.correlationId}
              onRetry={holds.reload}
            />
          </div>
        ) : activeHolds.length === 0 ? (
          <div className="card__body">
            <Note>
              {"No hold is in force on this backup set. Every snapshot here is governed by the " +
                "retention chain alone."}
            </Note>
          </div>
        ) : (
          <>
            <div className="table-scroll">
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">Snapshot run</th>
                    <th scope="col">Reason</th>
                    <th scope="col">Placed by</th>
                    <th scope="col">Placed</th>
                    <th scope="col" style={{ textAlign: "right" }}>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {activeHolds.map((h) => (
                    <tr key={h.holdId}>
                      <td className="mono" style={{ fontSize: "var(--text-sm)" }}>{h.runId}</td>
                      <td>{h.reason}</td>
                      <td className="mono">{h.placedBy}</td>
                      <td className="mono">{stamp(h.placedAt)}</td>
                      <td>
                        <div style={{ display: "flex", justifyContent: "flex-end" }}>
                          <button
                            className="btn btn--sm btn--destructive"
                            aria-label={"Release hold " + h.holdId}
                            disabled={readOnly || release.busy || !release.ready}
                            onClick={() => {
                              setReleaseAcknowledged(false);
                              setReleasing(h);
                            }}
                          >
                            Release
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div style={{ padding: "0 18px 16px" }}>
              <Note>
                {"A hold is one person's recorded decision, with a reason and a name against it. " +
                  "Several may sit on one snapshot, and the snapshot survives until the last of " +
                  "them is released."}
              </Note>
            </div>
          </>
        )}
      </section>

      <ConfirmationDialog
        open={applying && !applyBusy}
        destructive={applyOutcome?.kind !== "stale" && applyOutcome?.kind !== "busy"}
        eyebrow="A deleted snapshot is not recoverable from here"
        title={"Delete " + plural(doomed.length, "snapshot") + " of " + setId}
        confirmLabel={applyOutcome?.kind === "stale" || applyOutcome?.kind === "busy" ? "Preview again" : "Apply plan"}
        disabled={
          applyOutcome?.kind === "stale" || applyOutcome?.kind === "busy" ? false : applyBusy || !applyAcknowledged
        }
        onCancel={closeApply}
        onConfirm={() => {
          if (applyOutcome?.kind === "stale" || applyOutcome?.kind === "busy") {
            closeApply();
            reloadBoth();
            return;
          }
          runApply();
        }}
      >
        <ul data-testid="apply-delete-list" style={{ margin: 0, paddingLeft: 18, display: "flex", flexDirection: "column", gap: 3 }}>
          {doomed.map((verdict) => (
            <li key={verdict.runId} className="mono" style={{ fontSize: "var(--text-sm)" }}>
              {stamp(verdict.startedAt) + " \u00b7 " + (verdict.snapshotId ?? verdict.runId)}
            </li>
          ))}
        </ul>
        <p style={{ margin: 0 }}>
          {plural(keeping.length + refused.length, "snapshot") + " stay. A refused snapshot is not touched."}
        </p>
        <p style={{ margin: 0 }}>
          <StorageSentence />
        </p>
        {applyOutcome?.kind === "stale" ? (
          <p data-testid="apply-stale" style={{ margin: 0, color: "var(--text)" }}>
            {"Nothing was deleted. This plan is stale: the snapshots, a hold, the selection, the configuration or the clock moved since you previewed it. Preview again to see the plan as it is now."}
          </p>
        ) : null}
        {applyOutcome?.kind === "busy" ? (
          <p data-testid="apply-busy" style={{ margin: 0, color: "var(--text)" }}>
            {applyOutcome.message !== undefined
              ? applyOutcome.message + " Nothing was deleted."
              : "Another apply is running for this set. Nothing was deleted. Wait for it to finish, then preview again."}
          </p>
        ) : null}
        {applyOutcome?.kind === "failed" ? (
          <p data-testid="apply-failed" style={{ margin: 0, color: "var(--text)" }}>
            {applyOutcome.message + " Nothing was deleted."}
          </p>
        ) : null}
        {applyOutcome?.kind === "stale" || applyOutcome?.kind === "busy" ? null : (
          <Acknowledgement checked={applyAcknowledged} onChange={setApplyAcknowledged}>
            {"I understand that these snapshots are deleted and cannot be recovered from here."}
          </Acknowledgement>
        )}
        <CommandEcho label="The same act from a terminal" commands={[snapshotRetentionApplyCommand(setId)]} />
      </ConfirmationDialog>

      <ConfirmationDialog
        open={holding !== null}
        eyebrow="Retention will not delete a held snapshot"
        title="Place a hold"
        confirmLabel="Place hold"
        disabled={hold.busy || holdReason.trim() === ""}
        onCancel={() => setHolding(null)}
        onConfirm={() => {
          const target = holding;
          if (target === null) return;
          hold.submit(
            target.runId,
            ({ configRevision, idempotencyKey }) =>
              api.holdSnapshot({
                backupSetId: setId,
                runId: target.runId,
                reason: holdReason.trim(),
                configRevision,
                idempotencyKey
              }),
            () => {
              setHolding(null);
              reloadBoth();
            }
          );
        }}
      >
        <p style={{ margin: "0 0 12px" }}>
          {holding === null
            ? ""
            : "A hold on run " + holding.runId + " stops retention expiring it, whatever the " +
              "chain says, until the hold is released. The reason is required: a hold nobody can " +
              "attribute is one nobody dares release."}
        </p>
        <label className="field">
          <span className="field__label">Reason</span>
          <input
            className="input"
            value={holdReason}
            onChange={(e) => setHoldReason(e.target.value)}
          />
        </label>
      </ConfirmationDialog>

      <ConfirmationDialog
        open={releasing !== null}
        destructive
        eyebrow="The retention chain governs it again"
        title="Release this hold"
        confirmLabel="Release hold"
        disabled={release.busy || !releaseAcknowledged}
        onCancel={() => setReleasing(null)}
        onConfirm={() => {
          const target = releasing;
          if (target === null) return;
          release.submit(
            target.holdId,
            ({ configRevision, idempotencyKey }) =>
              api.releaseSnapshotHold({
                backupSetId: setId,
                holdId: target.holdId,
                acknowledged: releaseAcknowledged,
                configRevision,
                idempotencyKey
              }),
            () => {
              setReleasing(null);
              reloadBoth();
            }
          );
        }}
      >
        <p style={{ margin: 0 }}>
          {releasing === null
            ? ""
            : "Releasing \u201c" + releasing.reason + "\u201d leaves run " + releasing.runId +
              " governed by the retention chain again, and the next pass may delete it. " +
              "Releasing deletes nothing by itself, and any other hold on that snapshot still " +
              "holds it."}
        </p>
        <div data-release-ack style={{ marginTop: 14 }}>
          <Acknowledgement checked={releaseAcknowledged} onChange={setReleaseAcknowledged}>
            {"I understand that releasing this hold lets the next retention run delete the snapshot."}
          </Acknowledgement>
        </div>
      </ConfirmationDialog>
    </>
  );
}

function ActionBadge({ verdict }: { verdict: SnapshotRetentionVerdict }) {
  if (verdict.action === "KEEP")
    return <StatusBadge tone="ok" icon="success">Keep</StatusBadge>;
  if (verdict.action === "DELETE")
    return <StatusBadge tone="warn" icon="warning">Delete</StatusBadge>;
  return <StatusBadge tone="neutral" icon="status-idle">Refused</StatusBadge>;
}
