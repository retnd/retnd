import { RetndError } from "@shared/api/contracts";
import type { RetndApi } from "@shared/api/contracts";

export const RETENTION_APPLY_POLL_MS = 1500;

const STALE_PREFIX = "RETENTION_PLAN_STALE: ";

function failure(text: string | undefined): RetndError {
  const stale = (text ?? "").startsWith(STALE_PREFIX);
  return new RetndError({
    code: stale ? "RETENTION_PLAN_STALE" : "INTERNAL",
    message: stale ? (text as string).slice(STALE_PREFIX.length) : text || "The retention apply failed.",
    remediation: "No files were deleted. Review the updated retention plan before continuing.",
    correlationId: "unavailable"
  });
}

export async function followRetentionApply(
  api: Pick<RetndApi, "getOperation">,
  operationId: string,
  isLive: () => boolean
): Promise<void> {
  for (;;) {
    await new Promise((resolve) => setTimeout(resolve, RETENTION_APPLY_POLL_MS));
    if (!isLive()) return;
    const operation = await api.getOperation(operationId);
    if (!isLive()) return;
    if (operation.status === "completed") return;
    if (operation.status === "failed") throw failure(operation.error);
  }
}
