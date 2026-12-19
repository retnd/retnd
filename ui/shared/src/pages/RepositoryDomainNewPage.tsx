import { useState } from "react";
import { useMounted } from "@shared/hooks/useMounted";
import { Link, useNavigate } from "react-router-dom";
import { useApi } from "@shared/api/ApiContext";
import { RetndError } from "@shared/api/contracts";
import type { StorageMedium } from "@shared/api/contracts";
import { useAsync } from "@shared/hooks/useAsync";
import { PageHeader } from "@shared/components/PageHeader";
import { WarningBanner } from "@shared/components/WarningBanner";
import { Choice } from "@shared/components/Choice";
import { Note, WireField } from "@shared/components/Definitions";
import { DOMAIN_BOUNDARIES } from "@shared/components/EngineBadge";
import { EngineOffNotice } from "@shared/components/EngineOffNotice";
import { CommandEcho } from "@shared/pages/CommandEcho";
import { repositoryCreateCommand } from "@shared/pages/repositoryCommands";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { TooltipId } from "@shared/tooltips/tooltips";

type Isolation = "shared" | "isolated";
type Ownership = "this" | "another-instance";
type PassphraseSource = "generate" | "file" | "env";

type Refusal = { kind: "engine" | "form"; message: string };

export function RepositoryDomainNewPage() {
  const navigate = useNavigate();
  const api = useApi();
  const [isolation, setIsolation] = useState<Isolation | null>(null);
  const [ownership, setOwnership] = useState<Ownership>("this");
  const [domain, setDomain] = useState("");
  const [description, setDescription] = useState("");
  const [location, setLocation] = useState("");
  const [medium, setMedium] = useState("");
  const mediums = useAsync<StorageMedium[]>(() => api.listStorageMediums(), [api]);
  const s3Mediums = (mediums.data ?? []).filter((m) => m.type === "s3");
  const [passphraseSource, setPassphraseSource] = useState<PassphraseSource>("file");
  const [passphraseRef, setPassphraseRef] = useState("");
  const [refusal, setRefusal] = useState<Refusal | null>(null);
  const [saving, setSaving] = useState(false);
  const mountedRef = useMounted();

  const ready =
    domain.trim() !== "" && isolation !== null && (passphraseSource === "generate" || passphraseRef.trim() !== "");

  async function create() {
    if (isolation === null) return;
    setRefusal(null);
    setSaving(true);
    try {
      await api.createRepositoryDomain({
        domain: domain.trim(),
        description: description.trim(),
        isolation,
        ...(passphraseSource === "generate"
          ? { generatePassphrase: true }
          : { passphrase: passphraseSource === "file" ? { file: passphraseRef.trim() } : { env: passphraseRef.trim() } }),
        location: medium === "" ? location.trim() : "",
        ...(medium === "" ? {} : { medium }),
        maintenanceOwner: ownership === "this" ? undefined : ownership
      });
      if (mountedRef.current) navigate("/repositories");
    } catch (e) {
      if (!mountedRef.current) return;
      const message =
        e instanceof RetndError ? e.api.message : "This repository domain could not be declared.";
      setRefusal({
        kind:
          e instanceof RetndError && e.api.code === "INCREMENTAL_ENGINE_DISABLED"
            ? "engine"
            : "form",
        message
      });
    } finally {
      if (mountedRef.current) setSaving(false);
    }
  }

  return (
    <>
      <PageHeader
        back={{ label: "Repository domains", onClick: () => navigate("/repositories") }}
        title="Define a repository domain"
        tip="repositories.define"
        subtitle="A new encrypted store that backup sets can be pointed at."
      />

      {refusal?.kind === "engine" ? <EngineOffNotice reason={refusal.message} /> : null}

      <WarningBanner
        tone="info"
        eyebrow="Declaring is not creating"
        title="Create writes the declaration; the store is written by the first backup run into it"
        tip="repositories.new.declaration"
        dismissible={false}
      >
        This saves the domain into this deployment&rsquo;s configuration —{" "}
        <WireField name="POST /repositories" /> — with its id, its sharing rule and a REFERENCE to
        the passphrase that will open it. No repository is created now and nothing here opens
        storage or reads your passphrase, so the domain appears on the fleet list as not yet
        readable — it holds no repository — until a backup set stores its first snapshot in it.
        That is the same lifecycle a domain named on the Repository domain step of Add backup set
        already has.
      </WarningBanner>

      <section className="card">
        <div className="card__header">
          <InfoTooltip id="repositories.new.identity">
            <h2 className="eyebrow">Identity</h2>
          </InfoTooltip>
        </div>
        <div className="card__body">
          <div
            style={{
              display: "grid",
              gridTemplateColumns: "repeat(auto-fit, minmax(240px, 1fr))",
              gap: "15px 18px"
            }}
          >
            <Field
              label="Domain id"
              wire="id"
              tip="repositories.new.id"
              placeholder="offsite-b2"
              mono
              value={domain}
              onChange={setDomain}
            />
            <Field
              label="Description"
              wire="description"
              tip="repositories.new.description"
              placeholder="Second copy, off site"
              value={description}
              onChange={setDescription}
            />
            <Field
              label="Storage location"
              wire="location"
              tip="repositories.new.location"
              placeholder="this deployment's own storage location"
              mono
              value={location}
              onChange={setLocation}
              disabled={medium !== ""}
            />
            <div style={{ display: "flex", flexDirection: "column", gap: 5 }}>
              {passphraseSource === "generate" ? null : (
                <>
                  <label className="field">
                    <span className="field__label">
                      {passphraseSource === "file"
                        ? "Passphrase file on this NAS"
                        : "Passphrase environment variable"}
                    </span>
                    <InfoTooltip
                      id="repositories.new.passphrase-ref"
                      style={{ display: "grid", alignItems: "stretch" }}
                    >
                      <input
                        className="input input--mono"
                        type="text"
                        value={passphraseRef}
                        placeholder={
                          passphraseSource === "file"
                            ? "/etc/retnd/offsite-b2.passphrase"
                            : "RETND_OFFSITE_B2_PASSPHRASE"
                        }
                        onChange={(e) => setPassphraseRef(e.target.value)}
                      />
                    </InfoTooltip>
                  </label>
                  <WireField name={"passphrase." + passphraseSource} />
                </>
              )}
              <div data-testid="passphrase-sources" style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                <InfoTooltip id="repositories.new.generate">
                  <button
                    className={"btn" + (passphraseSource === "generate" ? " btn--primary" : "")}
                    onClick={() => setPassphraseSource("generate")}
                  >
                    Generate one for me
                  </button>
                </InfoTooltip>
                <InfoTooltip id="repositories.new.passphrase-file">
                  <button
                    className={"btn" + (passphraseSource === "file" ? " btn--primary" : "")}
                    onClick={() => setPassphraseSource("file")}
                  >
                    A file
                  </button>
                </InfoTooltip>
                <InfoTooltip id="repositories.new.passphrase-env">
                  <button
                    className={"btn" + (passphraseSource === "env" ? " btn--primary" : "")}
                    onClick={() => setPassphraseSource("env")}
                  >
                    An environment variable
                  </button>
                </InfoTooltip>
              </div>
              {passphraseSource === "generate" ? (
                <p data-testid="generate-explainer" style={{ margin: "6px 0 0", fontSize: "var(--text-sm)", color: "var(--text-2)", maxWidth: "70ch" }}>
                  {"The engine generates 32 random bytes and writes them once, as a file only the engine's account can read, in a directory beside config.yaml and never under the backup root. The passphrase is never shown. This domain reads Degraded until the passphrase has been exported and the export confirmed."}
                </p>
              ) : null}
            </div>
          </div>
          <Note>
            The passphrase itself is never typed here and never travels over this API: what is
            saved is where to read it from. Losing it loses every snapshot in the domain, because
            nothing else can open the store. A passphrase produced by a COMMAND is declared from a
            terminal instead — <WireField name="retnd repository create --passphrase-command" /> —
            because it is a program and its arguments, and one box could only guess where they
            split.
          </Note>
          <Note>
            Leave the storage location empty and the domain is stored under this deployment&rsquo;s
            own storage location, which is the only place it can go without a storage medium. A
            location naming anywhere else is refused rather than quietly ignored; to put the
            repository in a bucket, choose a storage medium below instead.
          </Note>
          <div
            data-testid="medium-field"
            style={{ marginTop: 15, display: "flex", flexDirection: "column", gap: 8 }}
          >
            <div style={{ display: "flex", flexDirection: "column", gap: 5, maxWidth: 420 }}>
              <div className="field">
                <label className="field__label" htmlFor="repository-medium">
                  Stored in
                </label>
                <InfoTooltip id="repositories.new.medium" style={{ display: "grid", alignItems: "stretch" }}>
                  <select
                    id="repository-medium"
                    className="input"
                    style={{ borderColor: "var(--text-3)" }}
                    value={medium}
                    disabled={s3Mediums.length === 0}
                    onChange={(e) => {
                      setMedium(e.target.value);
                      if (e.target.value !== "") setLocation("");
                    }}
                  >
                    <option value="">This machine</option>
                    {s3Mediums.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.id + " (s3, bucket " + m.bucket + (m.prefix ? "/" + m.prefix : "") + ")"}
                      </option>
                    ))}
                  </select>
                </InfoTooltip>
              </div>
              <WireField name="medium" />
            </div>
            {mediums.error !== null ? (
              <Note>
                <span data-testid="medium-none">
                  The declared storage mediums could not be read, so only This machine is offered.
                  Reload the page to try again.
                </span>
              </Note>
            ) : !mediums.loading && s3Mediums.length === 0 ? (
              <Note>
                <span data-testid="medium-none">
                  No s3 storage medium is declared, so a domain can only be stored on this machine.
                  Declare one under <Link to="/settings#storage-destinations">storage destinations</Link>{" "}
                  in Settings first.
                </span>
              </Note>
            ) : null}
            {medium === "" ? (
              <p data-testid="medium-note" style={{ margin: 0, fontSize: "var(--text-sm)", color: "var(--text-2)" }}>
                This machine means no medium: the repository goes under this deployment&apos;s backup
                root. Nothing is chosen for you, and a domain is only stored in a bucket when you pick one.
              </p>
            ) : (
              <div data-testid="medium-fixed">
                <WarningBanner
                  tone="warn"
                  eyebrow="Fixed once written"
                  title="This domain's location is fixed once the domain holds a snapshot"
                  dismissible={false}
                >
                  The repository will be stored in the bucket of storage medium {medium}. There is no
                  way to move it afterwards: once a snapshot exists, a configuration that points the
                  domain anywhere else is refused, and the medium cannot be removed while the domain
                  names it. Choose the bucket you mean to keep.
                </WarningBanner>
              </div>
            )}
          </div>
        </div>
      </section>

      <section className="card">
        <div className="card__header">
          <InfoTooltip id="repositories.may-share">
            <h2 className="eyebrow">Sharing</h2>
          </InfoTooltip>
        </div>
        <div className="card__body">
          <div
            style={{
              display: "grid",
              gridTemplateColumns: "repeat(auto-fit, minmax(280px, 1fr))",
              gap: 10
            }}
          >
            <Choice
              name="domain-isolation"
              title="Shared"
              wire="may_share=true"
              tip="repositories.new.shared"
              detail="Several backup sets may store snapshots here and deduplicate against each other."
              checked={isolation === "shared"}
              onChange={() => setIsolation("shared")}
            />
            <Choice
              name="domain-isolation"
              title="Isolated"
              wire="may_share=false"
              tip="repositories.new.isolated"
              detail="Exactly one backup set. A second set pointed here is refused rather than quietly admitted."
              checked={isolation === "isolated"}
              onChange={() => setIsolation("isolated")}
            />
          </div>

          {isolation === null ? null : (
          <div style={{ marginTop: 14 }}>
            <WarningBanner
              tone={isolation === "shared" ? "warn" : "info"}
              eyebrow="What sharing means"
              title={
                isolation === "shared"
                  ? "Sets in this domain share all six of these"
                  : "An isolated domain shares none of these with any other set"
              }
              tip="repositories.new.boundaries"
              dismissible={false}
            >
              <ul
                style={{
                  margin: "6px 0 0",
                  paddingLeft: 18,
                  fontSize: 13,
                  display: "flex",
                  flexDirection: "column",
                  gap: 3
                }}
              >
                {DOMAIN_BOUNDARIES.map((boundary) => (
                  <li key={boundary.title}>
                    <strong>{boundary.title}</strong>
                    {" \u2014 " + boundary.detail}
                  </li>
                ))}
              </ul>
            </WarningBanner>
          </div>
          )}
        </div>
      </section>

      <section className="card">
        <div className="card__header">
          <InfoTooltip id="repositories.maintenance-transfer">
            <h2 className="eyebrow">Maintenance ownership</h2>
          </InfoTooltip>
        </div>
        <div className="card__body">
          <div
            style={{
              display: "grid",
              gridTemplateColumns: "repeat(auto-fit, minmax(280px, 1fr))",
              gap: 10
            }}
          >
            <Choice
              name="domain-ownership"
              title="This instance maintains it"
              tip="repositories.new.maintain-here"
              detail="This deployment compacts the store and reclaims its space, if nothing else already maintains it: declaring is refused when a maintenance record names somebody else."
              checked={ownership === "this"}
              onChange={() => setOwnership("this")}
            />
            <Choice
              name="domain-ownership"
              title="Another instance maintains it"
              wire="maintenance_owner=another-instance"
              tip="repositories.new.maintain-elsewhere"
              detail="This deployment reads and writes snapshots here. It is the answer that lets the declaration through when the store is already maintained elsewhere; nothing about maintenance is recorded by it."
              checked={ownership === "another-instance"}
              onChange={() => setOwnership("another-instance")}
            />
          </div>
          <div style={{ marginTop: 14 }}>
            <Note>
              Neither answer claims anything. Maintenance ownership is a durable record taken by
              whichever instance first maintains an unclaimed repository, and after that it moves
              only by transfer (ADR 0017) — so declaring a domain cannot make this deployment its
              maintainer. What the answer decides is whether this declaration is ALLOWED to be a
              claim: with &ldquo;this instance&rdquo; chosen, a domain whose maintenance record
              already names somebody else is refused, and the refusal says who holds it.
            </Note>
          </div>
          <Note>
            {ownership === "this"
              ? "Exactly one instance may maintain a domain, and ownership moves by transfer, never by claim: an instance that simply decided it was the owner is how two of them compact one store at once. Choosing this answer records nothing — it only decides that a domain somebody else already maintains is refused here rather than quietly re-declared."
              : "This deployment will still read and write snapshots here. Nothing on this screen can make it the owner, or stop it becoming one: ownership is transferred by the instance that holds it, and this answer is not written into the configuration at all."}
          </Note>
        </div>
      </section>

      {refusal?.kind === "form" ? (
        <WarningBanner
          tone="danger"
          eyebrow="Not declared"
          title="This deployment refused the declaration"
          tip="repositories.new.refused"
          dismissible={false}
        >
          {refusal.message} Nothing was written, and this form keeps what you typed.
        </WarningBanner>
      ) : null}

      <div style={{ marginBottom: 14 }}>
        <CommandEcho
          label="The same act from a terminal"
          commands={[
            repositoryCreateCommand({
              domain: domain.trim() === "" ? "DOMAIN" : domain.trim(),
              isolation: isolation ?? undefined,
              description: description.trim(),
              location: location.trim(),
              medium: medium === "" ? undefined : medium,
              owner: ownership === "this" ? undefined : ownership,
              passphrase:
                passphraseSource === "generate"
                  ? { kind: "generate" }
                  : { kind: passphraseSource, value: passphraseRef.trim() }
            })
          ]}
        />
      </div>

      <div style={{ display: "flex", gap: 10, justifyContent: "flex-end", alignItems: "center", flexWrap: "wrap" }}>
        {isolation === null ? (
          <span data-testid="create-disabled-reason" style={{ fontSize: "var(--text-sm)", color: "var(--text-2)" }}>
            Choose Shared or Isolated: there is no default for this.
          </span>
        ) : null}
        <InfoTooltip id="repositories.new.back">
          <button className="btn" onClick={() => navigate("/repositories")}>
            Back to repository domains
          </button>
        </InfoTooltip>
        <InfoTooltip id="repositories.new.create" alignEnd>
          <button
            className="btn btn--primary"
            disabled={!ready || saving}
            title={
              ready
                ? "Declare this repository domain"
                : "A domain needs an id and somewhere to read its passphrase from"
            }
            onClick={() => void create()}
          >
            {saving ? "Declaring\u2026" : "Create domain"}
          </button>
        </InfoTooltip>
      </div>
    </>
  );
}

function Field({
  label,
  wire,
  tip,
  placeholder,
  mono,
  value,
  onChange,
  disabled
}: {
  label: string;
  wire: string;
  tip: TooltipId;
  placeholder: string;
  mono?: boolean;
  value: string;
  onChange(next: string): void;
  disabled?: boolean;
}) {
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 5 }}>
      <label className="field">
        <span className="field__label">{label}</span>
        <InfoTooltip id={tip} style={{ display: "grid", alignItems: "stretch" }}>
          <input
            className={"input" + (mono ? " input--mono" : "")}
            type="text"
            value={value}
            placeholder={placeholder}
            disabled={disabled}
            onChange={(e) => onChange(e.target.value)}
          />
        </InfoTooltip>
      </label>
      <WireField name={wire} />
    </div>
  );
}
