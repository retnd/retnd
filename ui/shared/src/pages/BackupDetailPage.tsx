/**
 * One artifact: what it is, what happened to it, and where its bytes
 * actually are.
 *
 * The page is three panels and the third is the one with a rule attached.
 * Copies are described by PlacementList, and the sentences explaining the
 * verification ladder and what a retrieval costs are fetched from the
 * service rather than written here, because those words are what an
 * operator reads while deciding whether a backup is safe, and a paraphrase
 * kept in a frontend eventually says something the engine does not.
 *
 * Both fetches are page-local rather than on the shared graph, and each
 * says why at the call site. The artifact one is the more interesting: it
 * changes identity on every navigation, so the stale-data-while-loading
 * behaviour that is correct for a singleton resource would show one
 * artifact's fields under another artifact's URL.
 */
import { useCallback, useState } from "react";
import { useMounted } from "@shared/hooks/useMounted";
import { useNavigate, useParams } from "react-router-dom";
import { useApi } from "@shared/api/ApiContext";
import { useAsync } from "@shared/hooks/useAsync";
import { PageHeader } from "@shared/components/PageHeader";
import { StatusBadge } from "@shared/components/StatusBadge";
import { RetentionBadges, RetentionPolicyBadge } from "@shared/components/RetentionBadge";
import { LifecycleTimeline } from "@shared/components/LifecycleTimeline";
import { ArtifactAssuranceCard } from "@shared/assurance/RecoverArtifact";
import { useBackupFacts } from "@shared/assurance/verificationModel";
import type { BackupFacts } from "@shared/assurance/verificationModel";
import { PlacementList } from "@shared/components/PlacementList";
import { EncryptionDigests } from "@shared/encryption/EncryptionDigests";
import { VerifyRecoverableDialog } from "@shared/encryption/VerifyRecoverableDialog";
import { ErrorState } from "@shared/components/EmptyState";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { TooltipId } from "@shared/tooltips/tooltips";
import { bytes, stamp } from "@shared/utilities/format";
import { RETRY_ACCEPTED, isRetryable, retryRefusalSentence } from "./retryIngestion";
import { RetireDialog } from "./RetireDialog";
import { MoveCopyAsideDialog } from "./MoveCopyAsideDialog";
import { RetndError } from "@shared/api/contracts";
import type { ArtifactRetentionPolicy, BackupArtifact } from "@shared/types/backup";

export function BackupDetailPage({ readOnly = false }: { readOnly?: boolean }) {
  // The route is three segments (App.tsx: /backups/:source/:set/:name),
  // matching what an artifact id is made of, so it arrives here in the
  // three pieces core joins to build it and is joined back the same way
  // (model.ArtifactID.String(), core/internal/model/ids.go) for the one
  // thing that wants it whole: the API, whose own path is
  // /backups/{source}/{set}/{name}. React Router has already unescaped
  // each segment, which is why this joins the decoded parts rather than
  // touching the raw path (issue #677).
  const { source = "", set = "", name = "" } = useParams();
  const artifactId = source + "/" + set + "/" + name;
  const api = useApi();
  const navigate = useNavigate();
  // The outcome of the recovery press below, so a rejected call has a
  // visible answer instead of a silent no-op. Same shape and same reason
  // as QuarantinePage's, which learned it the same way.
  const [recovery, setRecovery] = useState<{ tone: "ok" | "bad"; text: string } | null>(null);
  const [retrying, setRetrying] = useState(false);
  const [moveAsideOffer, setMoveAsideOffer] = useState<string | null>(null);
  const [moveAsideOpen, setMoveAsideOpen] = useState(false);
  const mountedRef = useMounted();
  // Page-local, like the sibling BackupSetDetailPage (mandatory review on
  // #144): nothing else reads this particular artifact, so there is no
  // duplicate fetch to eliminate by putting it on the shared graph, and
  // going through App.tsx's app-wide resource mechanism actively hurt here
  // — this "resource" changes identity on every navigation to a different
  // artifact, so the loading transition that correctly preserves stale
  // data for a genuinely singleton resource instead let one artifact's
  // fields render under a different artifact's URL while the new fetch was
  // in flight.
  const artifact = useAsync(() => api.getArtifact(artifactId), [api, artifactId]);
  // The verification ladder and the retrieval disclosure, in the backend's
  // own words (GET /settings). Fetched here rather than transcribed into
  // PlacementList, because those sentences are what an operator reads
  // while deciding whether a backup is safe, and a paraphrase kept in a
  // frontend is a paraphrase that eventually says something the engine
  // does not. It is deliberately NOT gated on: if it fails, the copies
  // still render and the explanatory sentences are simply absent, which
  // is a worse page and not a wrong one.
  //
  // Page-local rather than a shared graph node, matching the retention
  // card, which fetches the same document the same way. Settings IS a
  // singleton and would eventually belong on the graph, but putting it
  // there means App.tsx owning a fetch and a poll for it, and this page
  // wants the answer once, at open, and does not care if it goes stale
  // while somebody reads one backup's detail. When a third reader
  // appears, that is the change to make.
  const settings = useAsync(() => api.getSettings(), [api]);
  // What is known about this backup's verification (issue #1134): the lifecycle,
  // the Validation result and the Copies block below read the same facts the
  // Assurance card above does.
  const facts = useBackupFacts(artifactId);
  // EPIC N (issue #995): each copy's own encryption record, read once for the
  // page. A server that does not offer the route, or a deployment with no
  // configuration to encrypt under, reads as "no encryption information": the
  // Encryption column is then not drawn, which is not a claim that anything is
  // plaintext.
  const copies = useAsync(
    () =>
      typeof api.listEncryptionCopies === "function"
        ? api.listEncryptionCopies(artifactId).catch(() => null)
        : Promise.resolve(null),
    [api, artifactId]
  );
  // Issue #1528: the Retire dialog, and for a backup that is already RETIRED
  // the record the engine kept (who, when, why, what replaces it), read from
  // the same preview route the dialog uses.
  const [retireOpen, setRetireOpen] = useState(false);
  const retiredState = artifact.data?.state === "RETIRED";
  const retirement = useAsync(
    () => (retiredState ? api.previewRetirement(artifactId).then((p) => p.retirement ?? null) : Promise.resolve(null)),
    [api, artifactId, retiredState]
  );
  // For a FAILED backup, what the source says now (the same preview the
  // Retire dialog reads): when the file is gone, retrying cannot fetch it, and
  // the design switches Retry off and says why rather than offering a press
  // that can only fail again. Nothing is decided here when the host cannot be
  // asked: Retry stays on.
  //
  // Issue #1594: one FAILED shape keeps Retry on with its source gone. When
  // the backup's own copy already sits at its final name (the engine says so
  // with RETIRE_OWN_COPY_AT_FINAL_NAME), retry keeps that copy if it still
  // matches the checksum recorded when it was verified, so it is the way out
  // rather than a press that can only fail.
  const failedState = artifact.data?.state === "FAILED";
  const sourceNow = useAsync(
    () =>
      failedState
        ? api
            .previewRetirement(artifactId)
            .then((p) => ({ check: p.source_check as string, ownCopy: p.refusal?.code === "RETIRE_OWN_COPY_AT_FINAL_NAME" }))
            .catch(() => ({ check: "", ownCopy: false }))
        : Promise.resolve({ check: "", ownCopy: false }),
    [api, artifactId, failedState]
  );
  const [verifying, setVerifying] = useState<string | null>(null);
  const [failedVerify, setFailedVerify] = useState<Record<string, string>>({});
  const [verifyEnded, setVerifyEnded] = useState(false);
  // The page is re-read when the dialog is CLOSED, not when the run ends: a
  // re-read blanks the page while it loads, and the ending is what the
  // operator is reading in the dialog.
  const onVerifyEnded = useCallback((r: { medium: string; ok: boolean; reason: string | null }) => {
    setFailedVerify((m) => {
      const next = { ...m };
      if (r.ok || r.reason === null) delete next[r.medium];
      else next[r.medium] = r.reason;
      return next;
    });
    setVerifyEnded(true);
  }, []);
  const closeVerify = () => {
    setVerifying(null);
    if (verifyEnded) {
      setVerifyEnded(false);
      artifact.reload();
      copies.reload();
    }
  };

  if (artifact.error) return <ErrorState {...artifact.error} onRetry={artifact.reload} />;
  // Both checks matter: `data` is null only before the first successful
  // fetch, but navigating list -> artifact A -> back -> artifact B (or any
  // browser back/forward between two previously visited artifact URLs)
  // keeps this component mounted and re-runs this same useAsync with a new
  // artifactId, so `loading` flips back to true while `data` still holds
  // the PREVIOUS artifact until the new fetch resolves. Gating on loading
  // too closes that window instead of rendering stale fields under the new
  // URL.
  if (!artifact.data || artifact.loading) return null;

  const a = artifact.data;

  // Issue #662, in the browser. A quarantined backup gets three verbs on
  // the Quarantine page; a FAILED one had none, anywhere, and
  // `retryFailedIngestion` was declared in the contract and implemented
  // in the client with nothing in src/pages, src/components or src/hooks
  // calling it. The product's own premise is a NAS with no shell, so a
  // backup the browser cannot act on is a backup nobody can act on.
  //
  // What "stuck" is, and why it is read off the state rather than off the
  // two verdict fields.
  //
  // The first shape of this gate was `validation === "failed" &&
  // quarantine === null`, and it never fired on the artifact #662 is
  // about. A backup that failed an attempt carries no validation verdict
  // at all: nothing on that path writes one, so the wire reports
  // `validation: "pending"` (core/service/artifacts.go maps a nil verdict
  // to pending), and the conjunction was close to unsatisfiable besides —
  // the branch that DOES record a failed verdict is the one that drives
  // the artifact to QUARANTINED, where the record is non-null. So the
  // control rendered for a fixture and for no real backup.
  //
  // FAILED is the fact this card is for, and it is one field. It is the
  // state whose two exits are both operator-only (see
  // core/internal/lifecycle/state.go): no cycle will attempt this backup
  // again on its own, and the Quarantine page will never list it, because
  // it is not quarantined. Comparing against the one state this page has
  // a behaviour for leaves every other state alone, which is what a
  // client that does not own the lifecycle graph should do.
  const stuck = isRetryable(a);
  const goneFromHost = stuck && sourceNow.data?.check === "absent";
  const ownCopyKept = goneFromHost && !!sourceNow.data?.ownCopy;
  // Issue #1611: the same copy with the source still there. Retry compares it
  // with the source; a copy that does not match is refused by name and the
  // engine's sentence (shown below the buttons) says how to get past it.
  const ownCopyPresent = stuck && sourceNow.data?.check === "present" && !!sourceNow.data?.ownCopy;
  const sourceGone = goneFromHost && !ownCopyKept;

  const retryIngestion = () => {
    setRecovery(null);
    setMoveAsideOffer(null);
    setRetrying(true);
    api
      .retryFailedIngestion(a.id)
      .then(() => {
        // Accepted, not recovered, and the difference is measurable: the
        // CLI's `retry` exits 0 and prints "re-entering the pipeline" for
        // a backup whose very next cycle lands FAILED again on the same
        // FR-12 collision (measured in a container against a real retnd).
        // The verb's success says the row moved to DISCOVERED and nothing
        // about what happens next, so this sentence must not read as "it
        // is fixed", and the page goes and looks rather than asserting an
        // outcome the response does not carry.
        if (!mountedRef.current) return;
        setRecovery({ tone: "ok", text: RETRY_ACCEPTED + " While this card is still here, the backup is still FAILED." });
        artifact.reload();
      })
      .catch((e: unknown) => {
        if (!mountedRef.current) return;
        setRecovery({ tone: "bad", text: retryRefusalSentence(e) });
        if (e instanceof RetndError && e.api.overridableWith === "move_copy_aside") setMoveAsideOffer(e.api.message);
      })
      .finally(() => { if (mountedRef.current) setRetrying(false); });
  };

  return (
    <>
      <PageHeader
        back={{ label: "Backups", onClick: () => navigate("/backups") }}
        title={
          <span style={{ display: "inline-flex", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
            <span className="mono" style={{ fontSize: 19 }}>{a.filename}</span>
            {/* The green "Verified" that stood here said an ingest-time check had
                passed, next to the Assurance card below that says what is known now.
                That badge is retired (EPIC Q). A validation that failed is still said. */}
            {a.validation === "failed" ? (
              <StatusBadge tone="danger" icon="failure">
                Failed validation
              </StatusBadge>
            ) : null}
            {/* One or the other, never both (issue #523). A backup whose
                set was removed still has the tiers the journal last
                recorded, and showing them here would say a chain is
                keeping it when no chain will ever look at it again. */}
            {a.retentionPolicy === "configured" ? (
              <RetentionBadges classes={a.retentionClasses} />
            ) : (
              <RetentionPolicyBadge policy={a.retentionPolicy} />
            )}
          </span>
        }
      />

      <ArtifactAssuranceCard artifactId={a.id} readOnly={readOnly} />

      <div style={{ display: "grid", gridTemplateColumns: "minmax(0, 1fr) minmax(0, 1fr)", gap: 14, alignItems: "start" }}>
        <section className="card">
          <div className="card__header">
            <InfoTooltip id="backups.detail.artifact-card"><h2 className="eyebrow">Artifact</h2></InfoTooltip>
          </div>
          <dl
            style={{
              margin: 0, padding: "15px 18px", display: "grid",
              gridTemplateColumns: "150px 1fr", gap: "11px 14px", fontSize: "var(--text-sm)"
            }}
          >
            <Row label="Artifact ID" value={a.id} mono tip="backups.detail.id" />
            <Row label="Backup set" value={a.setName} tip="backups.detail.set" />
            <Row label="Remote original" value={a.remoteOriginalPath} mono tip="backups.detail.remote-original" />
            {/* The ingestion landing path, labelled as what it is. It is not
                evidence that a readable file is sitting there, and the Copies
                card below is what answers "where are the bytes". */}
            <Row label="Ingestion path" value={a.localPath} mono tip="backups.detail.ingestion-path" />
            <Row label="Producer timestamp" value={stamp(a.producedAt)} mono tip="backups.detail.produced-at" />
            <Row label="Received timestamp" value={stamp(a.receivedAt)} mono tip="backups.detail.received-at" />
            <Row label="Size" value={bytes(a.sizeBytes) + " \u00b7 " + a.sizeBytes + " B"} mono tip="backups.detail.size" />
            {/* The word "plaintext" only on a backup that has an encrypted copy, so a
                deployment with encryption off reads the label it always did. */}
            <Row label={copies.data?.some((c) => c.encrypted) ? "Checksum (plaintext)" : "Checksum"} value={a.checksumAlgorithm + ":" + a.checksum} mono tip="backups.detail.checksum" />
            <EncryptionDigests copies={copies.data} />
            {/* The verdict, and separately what to do about it. They were
                one ternary and it printed "Failed" for a backup whose
                validation had never run, which is the #662 artifact
                exactly: nothing records a verdict on the collision path,
                so this field is "pending" while the state is FAILED. A
                row labelled "Validation result" that reports a failure
                nothing measured is the same class of untruth as the card
                below not rendering at all. */}
            <Row label="Validation result" value={validationResultSentence(a, stuck, facts)} tip="backups.detail.validation" testId="validation-result" />
            <Row label="Retention classes" value={a.retentionClasses.join(", ") || "unclassified"} tip="backups.detail.retention-classes" />
            {/* Spelled out in the field list as well as badged in the
                header, because this row is the sentence an operator can
                act on: it says what happens to the file, and what to do
                if that is not what they want. */}
            <Row label="Retention policy" value={retentionPolicySentence(a.retentionPolicy)} tip="backups.detail.retention-policy" />
            <Row
              label="Remote source removed"
              value={a.remoteSourceRemovedAt ? stamp(a.remoteSourceRemovedAt) + " (after commit)" : "No — original retained"}
              tip="backups.detail.remote-removed"
            />
          </dl>
        </section>

        <section className="card">
          <div className="card__header">
            <InfoTooltip id="backups.detail.lifecycle-card"><h2 className="eyebrow">Lifecycle</h2></InfoTooltip>
          </div>
          <LifecycleTimeline artifact={a} facts={facts} />
          <p style={{ margin: 0, padding: "0 22px 20px", fontSize: "var(--text-sm)", color: "var(--text-3)", maxWidth: "60ch" }}>
            Remote deletion is a lifecycle consequence of a proven NAS copy — never
            an independent file operation.
          </p>
        </section>
      </div>

      {/* #662: the one control this page was missing. It is its own card
          rather than a button in the header, because the sentence beside
          it is half of the remedy: an operator meeting a FAILED backup
          has been told to intervene and never told with what. */}
      {stuck ? (
        <section className="card" style={{ marginTop: 14 }} data-testid="recovery-card">
          <div className="card__header">
            <InfoTooltip id="backups.detail.recovery-card"><h2 className="eyebrow">Recovery</h2></InfoTooltip>
          </div>
          <div style={{ padding: "15px 18px", display: "grid", gap: 10, fontSize: "var(--text-sm)" }}>
            <p style={{ margin: 0, color: "var(--text-2)", maxWidth: "72ch" }}>
              {sourceGone
                ? "This backup failed an attempt and its source file is gone from the host, so a retry has nothing left to fetch. Retiring it keeps the record and stops counting it as a failure."
                : ownCopyKept
                  ? "This backup failed an attempt and its source file is gone from the host, but its own copy is already at its final name. Retry keeps that copy if it still matches the checksum recorded when it was verified. If it does not, Retire… closes the books on it and leaves the file where it is."
                  : ownCopyPresent
                    ? "This backup failed an attempt and its own copy is already at its final name, with the source still on the host. Retry compares that copy with the source and keeps it if they match. If they do not, retry says so and names the way out; the copy is never overwritten."
                    : "This backup failed an attempt and is not quarantined, so no cycle will attempt it again on its own and the Quarantine page will not list it. Re-attempting it is the way back."}
            </p>
            <span style={{ display: "flex", gap: 7, flexWrap: "wrap" }}>
              <InfoTooltip id="backups.detail.retry">
                <button
                  className="btn btn--strong-edge"
                  style={{ minHeight: 44 }}
                  disabled={readOnly || retrying || sourceGone}
                  aria-describedby={sourceGone ? "retry-off-reason" : undefined}
                  onClick={retryIngestion}
                >
                  {retrying ? "Retrying…" : "Retry ingestion"}
                </button>
              </InfoTooltip>
              {/* Issue #1528: the second way out, for a backup whose source
                  is gone. The dialog asks the engine first and says why
                  when it would refuse. */}
              <InfoTooltip id="backups.detail.retire">
                <button className="btn btn--strong-edge" style={{ minHeight: 44 }} disabled={readOnly || retrying} onClick={() => setRetireOpen(true)}>
                  Retire…
                </button>
              </InfoTooltip>
            </span>
            {sourceGone ? (
              <p id="retry-off-reason" data-testid="retry-off-reason" style={{ margin: 0, color: "var(--text-2)", maxWidth: "72ch" }}>
                Retry is off because there is nothing left to copy: the host removed the source file.
              </p>
            ) : null}
            {recovery ? (
              <p
                role="status"
                style={{ margin: 0, maxWidth: "72ch", color: recovery.tone === "ok" ? "var(--text-2)" : "var(--danger)" }}
              >
                {recovery.text}
              </p>
            ) : null}
            {moveAsideOffer !== null ? (
              <span>
                <InfoTooltip id="backups.detail.move-copy-aside">
                  <button className="btn btn--strong-edge" style={{ minHeight: 44 }} disabled={readOnly || retrying} onClick={() => setMoveAsideOpen(true)}>
                    Move the copy aside and retry…
                  </button>
                </InfoTooltip>
              </span>
            ) : null}
          </div>
        </section>
      ) : null}

      {moveAsideOpen && moveAsideOffer !== null ? (
        <MoveCopyAsideDialog
          artifactId={a.id}
          localPath={a.localPath}
          sentence={moveAsideOffer}
          readOnly={readOnly}
          onClose={(moved) => {
            setMoveAsideOpen(false);
            if (moved) {
              setMoveAsideOffer(null);
              setRecovery(null);
              artifact.reload();
            }
          }}
        />
      ) : null}

      {retireOpen ? (
        <RetireDialog
          artifactId={a.id}
          readOnly={readOnly}
          onRetry={() => {
            setRetireOpen(false);
            retryIngestion();
          }}
          onClose={(changed) => {
            setRetireOpen(false);
            if (changed) artifact.reload();
          }}
        />
      ) : null}

      {retiredState ? (
        <section className="card" style={{ marginTop: 14 }} data-testid="retirement-card">
          <div className="card__header">
            <InfoTooltip id="backups.detail.retirement-card"><h2 className="eyebrow">Retired</h2></InfoTooltip>
          </div>
          <div style={{ padding: "15px 18px", display: "grid", gap: 8, fontSize: "var(--text-sm)" }}>
            <p style={{ margin: 0, color: "var(--text-2)", maxWidth: "72ch" }}>
              Retired is not a failure, and nothing is waiting on it. The record stays so the history still shows that this
              backup was attempted.
            </p>
            {retirement.data ? (
              <p style={{ margin: 0, maxWidth: "72ch" }}>
                {retirementSentence(retirement.data)}
              </p>
            ) : null}
            {retirement.data?.source_check === "absent" ? (
              <p style={{ margin: 0, color: "var(--text-2)", maxWidth: "72ch" }}>
                If the source file appears on the host again, the next cycle puts this backup back into the pipeline.
              </p>
            ) : null}
            {retirement.error ? (
              <p style={{ margin: 0, color: "var(--danger)", maxWidth: "72ch" }}>
                {"The retirement record could not be read: " + retirement.error.message}
              </p>
            ) : null}
          </div>
        </section>
      ) : null}

      {(a.offsiteRefusals ?? []).map((r) => (
        <section className="card" style={{ marginTop: 14 }} key={r.medium} data-testid="offsite-refusal-card">
          <div className="card__header">
            <h2 className="eyebrow">No offsite copy on {r.medium}</h2>
          </div>
          <div style={{ padding: "15px 18px", display: "grid", gap: 8, fontSize: "var(--text-sm)" }}>
            <p style={{ margin: 0, maxWidth: "72ch" }} data-testid="offsite-refusal-reason">
              The key this backup belongs at on {r.medium} is already taken by an object this installation has no record of,
              so nothing was uploaded and the local copy is the only one. Refused since {r.since}.
            </p>
            <p style={{ margin: 0, color: "var(--text-2)", maxWidth: "72ch" }} data-testid="offsite-refusal-next-step">
              {r.nextStep}
            </p>
          </div>
        </section>
      ))}

      <div style={{ marginTop: 14 }}>
        <PlacementList
          placements={a.placements}
          storage={settings.data?.schema.storage}
          showRecovery={!!facts}
          encryption={copies.data}
          failedVerify={failedVerify}
          onVerify={setVerifying}
        />
        {verifying !== null && copies.data?.find((c) => c.medium === verifying) ? (
          <VerifyRecoverableDialog
            artifactId={artifactId}
            copy={copies.data.find((c) => c.medium === verifying) as NonNullable<typeof copies.data>[number]}
            onClose={closeVerify}
            onEnded={onVerifyEnded}
          />
        ) : null}
      </div>
    </>
  );
}

/**
 * The Validation result row: the verdict this backup actually carries,
 * plus where to go about it.
 *
 * Three verdicts and not two. Before #662 this row was
 * `verified ? "Checksum passed" : "Failed ..."`, which reports a failure
 * for "pending" — and pending is not a rare case, it is what the wire
 * says for every backup no validator has ruled on, including the FAILED
 * one this whole page's Recovery card exists for. "Nothing has validated
 * this" and "something validated this and rejected it" are different
 * facts with different next steps, and the reassuring-looking collapse
 * was the one that hid the artifact the issue was filed about.
 *
 * The pointer is appended rather than substituted for the verdict, for
 * the same reason: where to go is not a verdict.
 */
function validationResultSentence(a: BackupArtifact, stuck: boolean, facts: BackupFacts | null): string {
  // "Pending" is what the wire says for a backup no ingest-time validator ruled
  // on. That is not the same as nothing having checked it since: a scrub that
  // read the copy back and matched its hash is a recorded fact (issue #1134),
  // and this row says so instead of contradicting the Copies block under it.
  const sinceIngest = facts?.contentAt
    ? "Not recorded at ingest. Content verified " + stamp(facts.contentAt) + " (the copy was read back and its hash matched)."
    : null;
  const verdict =
    a.validation === "verified"
      ? "Checksum passed"
      : a.validation === "failed"
        ? "Failed"
        : sinceIngest ?? "Not recorded — nothing has validated this backup";
  if (stuck) {
    return verdict + " · this backup is FAILED and not quarantined, so it is not on the Quarantine page: see Recovery below";
  }
  if (a.quarantine) return verdict + " · see Quarantine";
  return verdict;
}

/**
 * The one-line answer to "what will eventually delete this backup".
 *
 * The governed case names the chain in the vocabulary the rest of the page
 * already uses rather than repeating the tier badges above it. The other
 * two say the consequence: a backup under no policy is one nothing will
 * ever delete, so it holds its space until somebody acts, and a server
 * that did not answer leaves this page unable to say which of the two is
 * true, which is a gap rather than reassurance.
 */
function retentionPolicySentence(policy: ArtifactRetentionPolicy): string {
  switch (policy) {
    case "configured":
      return "This backup set's retention chain decides when this is deleted.";
    case "none":
      return (
        "None. This backup set's configuration was removed, so no retention chain selects or expires this" +
        " backup: nothing here will ever delete it. Create the backup set again to put it back under a" +
        " policy, or remove the file yourself."
      );
    default:
      return (
        "This server did not say, so this page cannot tell you whether anything will ever delete this" +
        " backup. Updating retnd restores the answer; the retnd unconfigured command" +
        " has it in the meantime."
      );
  }
}

/** One field of the artifact card. `tip` is the registry entry explaining
 *  what the field IS, which every field here wants: these labels are the
 *  engine's vocabulary, and a checksum algorithm or an ingestion path is
 *  not self-describing to somebody meeting it for the first time (#834).
 *  The icon sits beside the label rather than inside it, and the label
 *  keeps an element of its own, so the term a reader searches for is
 *  still exactly the term on screen. */
function Row({ label, value, mono, tip, testId }: { label: string; value: string; mono?: boolean; tip: TooltipId; testId?: string }) {
  return (
    <>
      <dt style={{ color: "var(--text-2)" }}>
        <span>{label}</span>
        <InfoTooltip id={tip} />
      </dt>
      <dd
        className={mono ? "mono" : undefined}
        data-testid={testId}
        style={{ margin: 0, wordBreak: "break-all" }}
      >
        {value}
      </dd>
    </>
  );
}

/** One sentence for a kept retirement record (issue #1528), in the design's
 *  words: what the source looked like, what replaces it, who and when. */
function retirementSentence(r: { actor_kind: string; actor: string; retired_at: string; source_check: string; superseded_by: string; failure_reason: string; note: string }): string {
  const source = r.source_check === "absent" ? "Source gone from the host." : r.source_check === "present" ? "Retired although the source was still on the host." : "Retired without confirming the source.";
  const replaced = r.superseded_by ? " Replaced by " + r.superseded_by + "." : " Nothing replaces it.";
  const who = r.actor_kind === "automatic" ? "Retired automatically" : r.actor_kind === "agent" ? "Retired by " + (r.actor || "an agent") + " with a person's approval" : "Retired by " + (r.actor || "an operator");
  return source + replaced + " " + who + ", " + stamp(r.retired_at) + "." + (r.note ? " Note: " + r.note : "");
}
