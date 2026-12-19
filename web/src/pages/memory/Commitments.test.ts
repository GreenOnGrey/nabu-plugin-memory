import { describe, expect, it } from "vitest";
import { COMMITMENT_DIRECTIONS, commitmentsQuery } from "./Commitments";

// FTR.NAB.MEM-0002 R5: the fourth segment of the direction of the Commitments tab.
describe("FTR.NAB.MEM-0002 R5: the direction of the commitments", () => {
  it("has the segment «Subordinates owe» after «Owed to me»", () => {
    expect(COMMITMENT_DIRECTIONS).toEqual(["", "mine", "theirs", "subordinate"]);
  });

  it("asks the API for the chosen direction and one tag", () => {
    expect(commitmentsQuery("subordinate", "open", null)).toBe("state=open&direction=subordinate");
    expect(commitmentsQuery("", "closed", { id: "p1", kind: "person" })).toBe("state=closed&person=p1");
    expect(commitmentsQuery("theirs", "open", { id: "t1", kind: "topic" })).toBe("state=open&direction=theirs&topic=t1");
  });
});
