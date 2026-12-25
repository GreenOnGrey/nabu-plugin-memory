import { describe, expect, it } from "vitest";
import type { CommTag } from "../../api/types";
import { isTagId, withSelectedTag } from "./selection";

const person = (id: string, label: string): CommTag => ({ id, kind: "person", label, days: 1, notes: 1 });
const topic = (id: string, label: string): CommTag => ({ id, kind: "topic", label, days: 1, notes: 1 });

// FTR.NAB.MEM-0001 R22: a tag chosen by the address is shown even when outside the first 200.
describe("selected tag in the filter", () => {
  it("adds a person outside the loaded list", () => {
    const list = [person("p1", "Alice")];
    const chosen = person("p2", "Bob");
    expect(withSelectedTag(list, chosen)).toEqual([...list, chosen]);
  });

  it("does not duplicate a person already in the list", () => {
    const list = [person("p1", "Alice")];
    expect(withSelectedTag(list, person("p1", "Alice"))).toBe(list);
  });

  it("adds a topic outside the loaded list", () => {
    const list = [topic("t1", "Alpha")];
    const chosen = topic("t2", "Beta");
    expect(withSelectedTag(list, chosen)).toEqual([...list, chosen]);
  });

  it("returns the list when nothing is selected", () => {
    const list = [person("p1", "Alice")];
    expect(withSelectedTag(list, undefined)).toBe(list);
  });

  it("accepts only UUID tag ids from the address", () => {
    expect(isTagId("d98bb7dd-ae2e-4499-96b9-faaa7e8dc956")).toBe(true);
    expect(isTagId("not-a-uuid")).toBe(false);
  });
});
