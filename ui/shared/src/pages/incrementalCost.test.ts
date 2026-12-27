import { describe, expect, it } from "vitest";
import { INCREMENTAL_COST_BASELINE, incrementalCostSentence } from "./incrementalCost";

describe("the wizard's cost sentence for the incremental engine", () => {
  it("says there is no recorded time to quote when there is no recorded baseline", () => {
    const sentence = incrementalCostSentence(null);
    expect(sentence).toContain("reads the whole tree");
    expect(sentence).toContain("There is no recorded time to quote, and only one NAS, with one array of spinning disks, has been measured.");
    expect(sentence).toContain("needs about 250 MiB of memory plus 0.7 KiB for every file and directory in the tree");
  });

  it("quotes the recorded medians of docs/perf/epic-w-incremental.md for the million-file tree", () => {
    expect(INCREMENTAL_COST_BASELINE).not.toBeNull();
    const sentence = incrementalCostSentence(INCREMENTAL_COST_BASELINE);
    expect(sentence).toContain("a tree of 990,000 files of 4 KiB each took about 118 seconds the first time");
    expect(sentence).toContain("about 137 seconds on each later run, reading 4 GB each time");
    expect(sentence).toContain("It needs about 250 MiB of memory plus 0.7 KiB for every file and directory in the tree, and that run peaked at about 827 MiB.");
    expect(sentence).not.toContain("Memory grows with the number of files");
    expect(sentence).toContain("One NAS with one array of spinning disks took several times longer in one recorded run. No other NAS has been measured.");
    expect(sentence).not.toContain("NAS has not been measured");
  });

  it("quotes exactly the figures it is given", () => {
    const sentence = incrementalCostSentence({
      host: "host-x",
      tree: "tree-x",
      firstRun: "first-x",
      laterRun: "later-x",
      sourceRead: "read-x",
      peakMemory: "memory-x"
    });
    expect(sentence).toContain("On host-x, a tree of tree-x took first-x the first time and later-x on each later run, reading read-x each time.");
    expect(sentence).toContain("peaked at memory-x.");
  });
});
