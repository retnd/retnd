export interface IncrementalCostBaseline {
  host: string;
  tree: string;
  firstRun: string;
  laterRun: string;
  sourceRead: string;
  peakMemory: string;
}

export const INCREMENTAL_COST_BASELINE: IncrementalCostBaseline | null = {
  host: "an arm64 Mac with 8 CPUs and its disk on an external drive",
  tree: "990,000 files of 4 KiB each",
  firstRun: "about 118 seconds",
  laterRun: "about 137 seconds",
  sourceRead: "4 GB",
  peakMemory: "about 827 MiB"
};

export function incrementalCostSentence(baseline: IncrementalCostBaseline | null): string {
  const shape =
    "Every run reads the whole tree to find what changed and stores only that, so a large tree costs source reads on every run.";
  if (baseline === null) {
    return shape + " How long that takes on a NAS has not been measured yet.";
  }
  return (
    shape +
    " On " + baseline.host + ", a tree of " + baseline.tree + " took " + baseline.firstRun +
    " the first time and " + baseline.laterRun + " on each later run, reading " + baseline.sourceRead + " each time." +
    " Memory grows with the number of files: that run peaked at " + baseline.peakMemory + "." +
    " A NAS has not been measured, and it will read a large tree more slowly."
  );
}
