import { describe, expect, it } from "vitest";
import { suggestUsername } from "./username";

describe("suggestUsername", () => {
  it.each([
    ["Malith de Silva", [], "malith"],
    ["Malith de Silva", ["malith"], "malithds"],
    ["Malith de Silva", ["malith", "malithds"], "malithdesilva"],
    ["Malith de Silva", ["malith", "malithds", "malithdesilva"], "malithds2"],
    ["Zoë", ["zoe"], "zoe2"],
    ["Al Ng", [], "aln"],
    ["X", [], "xuser2"],
    ["  ", [], ""],
    ["山田", [], ""],
  ])("%s, with %j taken: %s", (name, taken, want) => expect(suggestUsername(name, taken)).toBe(want));
});
