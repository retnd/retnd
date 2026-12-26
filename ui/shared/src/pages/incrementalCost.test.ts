import { describe, expect, it } from "vitest";
import { INCREMENTAL_COST_BASELINE, incrementalCostSentence } from "./incrementalCost";

describe("the wizard's cost sentence for the incremental engine", () => {
  it("says it has not been measured while the recorded baseline is empty", () => {
    expect(INCREMENTAL_COST_BASELINE).toBeNull();
    const sentence = incrementalCostSentence(INCREMENTAL_COST_BASELINE);
    expect(sentence).toContain("reads the whole tree");
    expect(sentence).toContain("has not been measured yet");
    expect(sentence).not.toMatch(/\d/);
  });

  it("quotes exactly the figures it is given once there are some", () => {
    const sentence = incrementalCostSentence({
      host: "host-x",
      tree: "tree-x",
      firstRun: "first-x",
      laterRun: "later-x",
      sourceRead: "read-x"
    });
    expect(sentence).toContain("On host-x, a tree of tree-x took first-x the first time and later-x on each later run, reading read-x each time.");
    expect(sentence).not.toContain("not been measured");
  });
});
