import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { BackupDetailPage } from "@shared/pages/BackupDetailPage";
import type { BackupArtifact } from "@shared/types/backup";

const NEXT_STEP =
  "That object may be the only copy of an older backup. Copy it somewhere else (another key, bucket or folder) and check your copy, then delete the original. Keep your copy: the new upload is this artifact, not that older backup. Delete it only when you know you don't need it.";

function artifact(over: Partial<BackupArtifact> = {}): BackupArtifact {
  return {
    id: "production/pg/three.dump",
    setId: "production/pg",
    setName: "Production PostgreSQL",
    filename: "three.dump",
    remoteOriginalPath: "db01:/srv/dumps/three.dump",
    localPath: "/data/backups/production/pg/three.dump",
    producedAt: "2026-08-28T01:58:44+02:00",
    receivedAt: "2026-08-28T02:00:53+02:00",
    sizeBytes: 4096,
    checksum: "deadbeef",
    checksumAlgorithm: "sha256",
    state: "COMPLETE",
    validation: "verified",
    retentionClasses: ["daily"],
    retentionPolicy: "configured",
    remoteSourceRemovedAt: "2026-08-28T02:01:01+02:00",
    quarantine: null,
    placements: [],
    ...over
  };
}

function renderDetail(a: BackupArtifact) {
  const api = createMockApi();
  vi.spyOn(api, "getArtifact").mockResolvedValue(a);
  vi.spyOn(api, "listArtifacts").mockResolvedValue([a]);
  render(
    <MemoryRouter initialEntries={["/backups/" + a.id]}>
      <ApiProvider api={api}>
        <Routes>
          <Route path="/backups/*" element={<BackupDetailPage />} />
        </Routes>
      </ApiProvider>
    </MemoryRouter>
  );
}

describe("a refused offsite copy, issue #1707", () => {
  it("says the key is taken, that the local copy is the only one, and what to do next", async () => {
    renderDetail(
      artifact({
        offsiteRefusals: [
          { medium: "offsite_s3", since: "2026-12-25T10:00:00Z", reason: "the destination key is taken", nextStep: NEXT_STEP }
        ]
      })
    );

    const card = await screen.findByTestId("offsite-refusal-card");
    expect(card.textContent).toContain("offsite_s3");
    expect(screen.getByTestId("offsite-refusal-reason").textContent).toContain("the local copy is the only one");
    expect(screen.getByTestId("offsite-refusal-next-step").textContent).toBe(NEXT_STEP);
  });

  it("shows nothing for an artifact nobody refused", async () => {
    renderDetail(artifact());
    await screen.findByRole("region", { name: "Copies" });
    expect(screen.queryByTestId("offsite-refusal-card")).toBeNull();
  });
});
