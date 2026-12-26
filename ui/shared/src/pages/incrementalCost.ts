export interface IncrementalCostBaseline {
  host: string;
  tree: string;
  firstRun: string;
  laterRun: string;
  sourceRead: string;
}

export const INCREMENTAL_COST_BASELINE: IncrementalCostBaseline | null = null;

export function incrementalCostSentence(baseline: IncrementalCostBaseline | null): string {
  const shape =
    "Every run reads the whole tree to find what changed and stores only that, so a large tree costs source reads on every run.";
  if (baseline === null) {
    return shape + " How long that takes on a NAS has not been measured yet.";
  }
  return (
    shape +
    " On " + baseline.host + ", a tree of " + baseline.tree + " took " + baseline.firstRun +
    " the first time and " + baseline.laterRun + " on each later run, reading " + baseline.sourceRead + " each time."
  );
}
