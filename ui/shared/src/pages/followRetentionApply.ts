import { RetndError } from "@shared/api/contracts";
import type { RetndApi } from "@shared/api/contracts";
import type { Operation } from "@shared/types/operation";

export const RETENTION_APPLY_POLL_MS = 1500;

const STALE_PREFIX = "RETENTION_PLAN_STALE: ";

function remediation(text: string): string {
  const marker = "some files may already have been deleted";
  const at = text.indexOf(marker);
  if (at >= 0) {
    return `Some files may already have been deleted${text.slice(at + marker.length)}. Open the retention plan again to see what is left before continuing.`;
  }
  if (text.includes("no files were deleted") || text.includes("nothing was deleted")) {
    return "No files were deleted. Review the updated retention plan before continuing.";
  }
  return "Open the retention plan again to see what is left before continuing.";
}

function failure(text: string | undefined): RetndError {
  const stale = (text ?? "").startsWith(STALE_PREFIX);
  return new RetndError({
    code: stale ? "RETENTION_PLAN_STALE" : "INTERNAL",
    message: stale ? (text as string).slice(STALE_PREFIX.length) : text || "The retention apply failed.",
    remediation: remediation(text ?? ""),
    correlationId: "unavailable"
  });
}

export async function followRetentionApply(
  api: Pick<RetndApi, "getOperation">,
  operationId: string,
  isLive: () => boolean
): Promise<Operation | undefined> {
  for (;;) {
    await new Promise((resolve) => setTimeout(resolve, RETENTION_APPLY_POLL_MS));
    if (!isLive()) return undefined;
    const operation = await api.getOperation(operationId);
    if (!isLive()) return undefined;
    if (operation.status === "completed") return operation;
    if (operation.status === "failed") throw failure(operation.error);
  }
}
