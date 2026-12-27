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

const MEMORY_COST = "It needs about 250 MiB of memory plus 0.7 KiB for every file and directory in the tree";

export function incrementalCostSentence(baseline: IncrementalCostBaseline | null): string {
  const shape =
    "Every run reads the whole tree to find what changed and stores only that, so a large tree costs source reads on every run.";
  if (baseline === null) {
    return shape + " " + MEMORY_COST + ". There is no recorded time to quote, and only one NAS, with one array of spinning disks, has been measured.";
  }
  return (
    shape +
    " On " + baseline.host + ", a tree of " + baseline.tree + " took " + baseline.firstRun +
    " the first time and " + baseline.laterRun + " on each later run, reading " + baseline.sourceRead + " each time." +
    " " + MEMORY_COST + ", and that run peaked at " + baseline.peakMemory + "." +
    " One NAS with one array of spinning disks took several times longer in one recorded run. No other NAS has been measured."
  );
}
