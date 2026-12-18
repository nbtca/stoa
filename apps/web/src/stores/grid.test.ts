import { describe, expect, it } from "vite-plus/test";
import { arrange, peerOrder, promoteSpeaker, setTalked, tilesPerPage } from "./grid.ts";

describe("arrange", () => {
  it("keeps the known order, drops people who left, and appends newcomers", () => {
    expect(arrange(["c", "gone", "a"], ["a", "b", "c"])).toEqual(["c", "a", "b"]);
  });
});

describe("promoteSpeaker", () => {
  // Grid index 0 is my own tile, so remote people start at index 1.
  const ids = Array.from({ length: tilesPerPage + 2 }, (_, i) => `p${i}`);

  it("swaps someone talking on page 2 with the quietest person on page 1", () => {
    for (const id of ids) {
      setTalked(id, 0);
    }
    setTalked("p9", 1200);
    for (const id of ids.slice(0, 7)) {
      setTalked(id, 500);
    }
    promoteSpeaker(ids, 1, 0);
    const next = peerOrder.value;
    expect(next.indexOf("p9")).toBe(7);
    expect(next.indexOf("p7")).toBe(9);
  });

  it("moves nobody for a short sound", () => {
    for (const id of ids) {
      setTalked(id, 0);
    }
    const before = peerOrder.value;
    setTalked("p10", 600);
    promoteSpeaker(ids, 1, 0);
    expect(peerOrder.value).toBe(before);
  });
});
