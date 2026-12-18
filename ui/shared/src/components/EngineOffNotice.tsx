import { Banner } from "@shared/components/Banner";

export function EngineOffNotice({ reason }: { reason: string }) {
  return (
    <div data-testid="engine-off-notice" data-tone="info" style={{ marginBottom: 14 }}>
      <Banner tone="info" role="status" dismissible={false} style={{ flexDirection: "column", alignItems: "stretch", gap: 6 }}>
        <div style={{ fontWeight: 600, fontSize: 13.5 }}>Incremental backup is turned off in this deployment</div>
        <div style={{ fontSize: "var(--text-sm)" }}>{reason}</div>
        <div style={{ fontSize: "var(--text-sm)" }}>
          Artifact backup sets keep working; incremental sets, and their snapshots, retention, maintenance and restores, are refused until it is turned on.
        </div>
      </Banner>
    </div>
  );
}
