import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";

import { useApi } from "@shared/api/ApiContext";
import { apiErrorOf, describeFailure, isEngineOff } from "@shared/api/failure";
import { Acknowledgement } from "@shared/components/Acknowledgement";
import { Banner } from "@shared/components/Banner";
import { ConfirmationDialog } from "@shared/components/ConfirmationDialog";
import { EngineBadge } from "@shared/components/EngineBadge";
import { EngineOffNotice } from "@shared/components/EngineOffNotice";
import { PageHeader } from "@shared/components/PageHeader";
import { HEALTH_PRESENTATION, StatusBadge } from "@shared/components/StatusBadge";
import { useAsync } from "@shared/hooks/useAsync";
import { useMounted } from "@shared/hooks/useMounted";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { backupSetTwinCommand } from "@shared/pages/backupSetCommands";
import type { BackupSet, BackupSetTwin, TwinItem } from "@shared/types/backup";
import { relativeAge, stamp } from "@shared/utilities/format";
import { backupSetPath } from "@shared/utilities/routes";

interface Refusal {
  code: string;
  message: string;
}

const DELETE_FROM_SOURCE = "delete_from_source";

function ItemList({ testId, items }: { testId: string; items: TwinItem[] }) {
  return (
    <ul data-testid={testId} style={{ margin: 0, paddingLeft: 0, listStyle: "none", display: "flex", flexDirection: "column", gap: 8 }}>
      {items.map((item) => (
        <li key={item.key} data-testid={"twin-item-" + item.key} style={{ fontSize: "var(--text-sm)", color: "var(--text)" }}>
          <span className="mono" style={{ fontWeight: 600 }}>{item.key}</span>
          {": " + item.detail}
        </li>
      ))}
    </ul>
  );
}

function CompareColumn({ testId, set, id }: { testId: string; set: BackupSet | undefined; id: string }) {
  const health = set ? HEALTH_PRESENTATION[set.state] : null;
  return (
    <div data-testid={testId} style={{ border: "1px solid var(--border-strong)", borderRadius: 8, padding: 14, display: "flex", flexDirection: "column", gap: 8, minWidth: 0 }}>
      <div className="mono" style={{ fontWeight: 600, overflowWrap: "anywhere" }}>{id}</div>
      {set === undefined ? (
        <div style={{ fontSize: "var(--text-sm)", color: "var(--text)" }}>This set is not in the list yet. Read both again in a moment.</div>
      ) : (
        <>
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
            <EngineBadge engine={set.engine} />
            {health === null ? null : (
              <span data-testid="compare-state">
                <StatusBadge tone={health.tone} icon={health.icon}>{health.label}</StatusBadge>
              </span>
            )}
          </div>
          <div style={{ fontSize: "var(--text-sm)", color: "var(--text)" }}>
            <div className="eyebrow" style={{ fontSize: 10 }}>Last run</div>
            <div data-testid="compare-last-run">
              {set.lastRunAt === null ? "No run yet" : stamp(set.lastRunAt) + " \u00b7 " + relativeAge(set.lastRunAt)}
            </div>
          </div>
          <div style={{ fontSize: "var(--text-sm)", color: "var(--text)" }}>
            <div className="eyebrow" style={{ fontSize: 10 }}>Newest known good</div>
            <div>{set.newestKnownGoodAt === null ? "None yet" : stamp(set.newestKnownGoodAt) + " \u00b7 " + relativeAge(set.newestKnownGoodAt)}</div>
          </div>
        </>
      )}
    </div>
  );
}

export function TwinBackupSetPage({ readOnly }: { readOnly: boolean }) {
  const api = useApi();
  const navigate = useNavigate();
  const mountedRef = useMounted();
  const params = useParams();
  const source = params.source ?? "";
  const set = params.set ?? "";
  const setId = source + "/" + set;

  const domains = useAsync(() => api.listRepositories(), [api]);
  const [domain, setDomain] = useState("");
  const [name, setName] = useState("");
  const [plan, setPlan] = useState<BackupSetTwin | null>(null);
  const [refusal, setRefusal] = useState<Refusal | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [acknowledged, setAcknowledged] = useState(false);
  const [created, setCreated] = useState<BackupSetTwin | null>(null);
  const sets = useAsync(() => (created === null ? Promise.resolve([] as BackupSet[]) : api.listSets()), [api, created]);

  const trimmedName = name.trim();
  const request = { repositoryDomain: domain, name: trimmedName === "" ? undefined : trimmedName };
  const defaultName = set + "-incremental";
  const deleteLine = plan?.cannotCarry.find((item) => item.key === DELETE_FROM_SOURCE);
  const oldSetReadOnly = deleteLine === undefined && (plan?.carries.some((item) => item.key === "read_only") ?? false);
  const destructive = !oldSetReadOnly;

  const refusedWith = (e: unknown) => {
    setRefusal({
      code: apiErrorOf(e)?.code ?? "",
      message: describeFailure(e, "The twin could not be planned.").message
    });
  };

  const showPlan = () => {
    setBusy(true);
    setRefusal(null);
    setPlan(null);
    setConfirming(false);
    setAcknowledged(false);
    api
      .twinBackupSet(source, set, request)
      .then((answer) => {
        if (mountedRef.current) setPlan(answer);
      })
      .catch((e) => {
        if (mountedRef.current) refusedWith(e);
      })
      .finally(() => {
        if (mountedRef.current) setBusy(false);
      });
  };

  const createTwin = () => {
    setBusy(true);
    api
      .twinBackupSet(source, set, { ...request, apply: true })
      .then((answer) => {
        if (!mountedRef.current) return;
        setConfirming(false);
        setPlan(null);
        setCreated(answer);
      })
      .catch((e) => {
        if (!mountedRef.current) return;
        setConfirming(false);
        setPlan(null);
        refusedWith(e);
      })
      .finally(() => {
        if (mountedRef.current) setBusy(false);
      });
  };

  const edited = () => {
    setPlan(null);
    setRefusal(null);
    setConfirming(false);
    setAcknowledged(false);
  };

  const planCommand = backupSetTwinCommand({ setId, repositoryDomain: domain, name: request.name });
  const applyCommand = backupSetTwinCommand({ setId, repositoryDomain: domain, name: request.name, apply: true });
  const oldSet = (sets.data ?? []).find((s) => s.id === setId);
  const twinSet = created === null ? undefined : (sets.data ?? []).find((s) => s.id === created.twinId);

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, maxWidth: 960 }}>
      <PageHeader
        back={{ label: "Back to " + setId, onClick: () => navigate(backupSetPath(source, set)) }}
        title="Twin as incremental"
        subtitle={setId + " \u00b7 a new incremental set beside this one"}
      />

      <p style={{ margin: 0, fontSize: "var(--text-sm)", color: "var(--text)" }}>
        An artifact set is never converted. The two engines identify what they store in incompatible ways, so a twin is a new set with a new lineage,
        beside this one. This set's configuration and journal are not touched.
      </p>

      {domains.error !== null && isEngineOff(domains.error) ? (
        <EngineOffNotice reason={describeFailure(domains.error, "Incremental backup is turned off.").message} />
      ) : created === null ? (
        <section data-testid="twin-form" className="card" style={{ display: "flex", flexDirection: "column", gap: 12, padding: 16 }}>
          <label className="field">
            <span className="field__label">Repository domain</span>
            <select
              className="input"
              style={{ borderColor: "var(--text-3)" }}
              value={domain}
              onChange={(e) => {
                setDomain(e.target.value);
                edited();
              }}
            >
              <option value="">Choose a repository domain</option>
              {(domains.data?.repositories ?? []).map((option) => (
                <option key={option.domain} value={option.domain}>{option.domain}</option>
              ))}
            </select>
          </label>
          <label className="field">
            <span className="field__label">Name of the twin (optional)</span>
            <input
              className="input"
              style={{ borderColor: "var(--text-3)" }}
              value={name}
              placeholder={defaultName}
              onChange={(e) => {
                setName(e.target.value);
                edited();
              }}
            />
          </label>
          <CommandEcho label="The same plan from a terminal" commands={domain === "" ? [] : [planCommand]} />
          <div>
            <button className="btn btn--primary" disabled={domain === "" || busy} onClick={showPlan}>Show plan</button>
          </div>
        </section>
      ) : null}

      {refusal === null ? null : (
        <div data-testid="twin-refusal">
          <Banner tone="danger" role="alert" dismissible={false} style={{ flexDirection: "column", alignItems: "stretch", gap: 6 }}>
            <div style={{ fontWeight: 600, fontSize: 13.5 }}>No twin was created, and nothing was written</div>
            <div data-testid="twin-refusal-sentence" style={{ fontSize: "var(--text-sm)", overflowWrap: "anywhere" }}>{refusal.message}</div>
            {refusal.code === "" ? null : <div className="mono" style={{ fontSize: 12 }}>{refusal.code}</div>}
          </Banner>
        </div>
      )}

      {plan === null ? null : (
        <section data-testid="twin-plan" className="card" style={{ display: "flex", flexDirection: "column", gap: 14, padding: 16 }}>
          <h2 style={{ margin: 0, fontSize: "var(--text-md)" }}>
            {"The plan for "}
            <span className="mono">{plan.twinId}</span>
          </h2>
          <div>
            <div className="eyebrow" style={{ marginBottom: 6 }}>Carries over</div>
            <ItemList testId="twin-carries" items={plan.carries} />
          </div>
          <div>
            <div className="eyebrow" style={{ marginBottom: 6 }}>Cannot carry over</div>
            <ItemList testId="twin-cannot-carry" items={plan.cannotCarry.filter((item) => item.key !== DELETE_FROM_SOURCE)} />
          </div>
          {deleteLine === undefined ? null : (
            <div data-testid="twin-delete-from-source">
              <Banner tone="warn" role="status" dismissible={false} style={{ flexDirection: "column", alignItems: "stretch", gap: 6 }}>
                <div style={{ fontWeight: 600, fontSize: 13.5 }}>This set deletes from its source</div>
                <div style={{ fontSize: "var(--text-sm)" }}>{deleteLine.detail}</div>
              </Banner>
            </div>
          )}
          <div>
            <div className="eyebrow" style={{ marginBottom: 6 }}>What the first run costs</div>
            <p data-testid="twin-first-run" style={{ margin: 0, fontSize: "var(--text-sm)", color: "var(--text)" }}>{plan.firstRun}</p>
          </div>
          <p data-testid="twin-nothing-written" style={{ margin: 0, fontSize: "var(--text-sm)", color: "var(--text)" }}>
            {"Nothing was written. This is only the plan for " + plan.twinId + " in repository domain " + plan.repositoryDomain + "."}
          </p>
          <CommandEcho label="The same create from a terminal" commands={[applyCommand]} />
          <div>
            <button
              className="btn btn--primary"
              disabled={readOnly || busy}
              onClick={() => {
                setAcknowledged(false);
                setConfirming(true);
              }}
            >
              Create twin
            </button>
          </div>
        </section>
      )}

      {created === null ? null : (
        <>
          <div data-testid="twin-result">
            <Banner tone="ok" role="status" dismissible={false} style={{ flexDirection: "column", alignItems: "stretch", gap: 6 }}>
              <div style={{ fontWeight: 600, fontSize: 13.5 }}>
                {"Created "}
                <Link to={backupSetPath(created.twinId.split("/")[0], created.twinId.split("/")[1])} className="mono">{created.twinId}</Link>
                {", an incremental twin of " + created.sourceId}
              </div>
              {created.createdUuid === undefined ? null : (
                <div style={{ fontSize: "var(--text-sm)" }}>
                  {"New lineage, uuid "}
                  <span data-testid="twin-uuid" className="mono">{created.createdUuid}</span>
                </div>
              )}
              <div style={{ fontSize: "var(--text-sm)" }}>
                {created.sourceId + " was not touched: its configuration and its journal rows are as they were. Next: run both until you trust the twin, then retire the old set."}
              </div>
              <div style={{ fontSize: "var(--text-sm)" }}>
                <Link to={backupSetPath(source, set)}>{"Open " + created.sourceId}</Link>
              </div>
            </Banner>
          </div>
          <section data-testid="twin-compare" className="card" style={{ display: "flex", flexDirection: "column", gap: 12, padding: 16 }}>
            <h2 style={{ margin: 0, fontSize: "var(--text-md)" }}>Both sets, side by side</h2>
            <p style={{ margin: 0, fontSize: "var(--text-sm)", color: "var(--text)" }}>
              While you run both until you believe it, compare their last runs here. Retiring the old set stays the existing disable and remove on its own page.
            </p>
            <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 12 }}>
              <CompareColumn testId="twin-compare-old" set={oldSet} id={created.sourceId} />
              <CompareColumn testId="twin-compare-new" set={twinSet} id={created.twinId} />
            </div>
            <div>
              <button className="btn" disabled={sets.loading} onClick={sets.reload}>Read both again</button>
            </div>
          </section>
        </>
      )}

      <ConfirmationDialog
        open={confirming && plan !== null}
        destructive={destructive}
        eyebrow={destructive ? "The old set keeps deleting from its source" : "Nothing in the old set changes"}
        title={"Create " + (plan?.twinId ?? "")}
        confirmLabel="Create twin"
        disabled={busy || (destructive && !acknowledged)}
        onCancel={() => setConfirming(false)}
        onConfirm={createTwin}
      >
        <p style={{ margin: 0 }}>
          {"This creates " + (plan?.twinId ?? "") + " in repository domain " + (plan?.repositoryDomain ?? "") + ". " + setId + " is not touched."}
        </p>
        {destructive ? (
          <>
            <p data-testid="twin-confirm-warning" style={{ margin: 0 }}>
              {setId + " keeps deleting each file it copies from its source, so the twin only sees what the old set has not removed yet. Turn the old set read-only first (backup-set read-only " + setId + " on) if the twin should see every file."}
            </p>
            <Acknowledgement checked={acknowledged} onChange={setAcknowledged}>
              I understand the old set keeps deleting from its source while both sets run.
            </Acknowledgement>
          </>
        ) : null}
        <CommandEcho label="The same create from a terminal" commands={[applyCommand]} />
      </ConfirmationDialog>
    </div>
  );
}
