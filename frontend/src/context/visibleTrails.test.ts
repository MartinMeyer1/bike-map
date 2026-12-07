// What the sidebar shows after the map publishes the trails it rendered: an
// edit to a trail (level, name, ratings...) reaches its card and the selected
// trail's details, not only the line on the map.
import { describe, expect, it } from "vitest";
import type { MVTTrail } from "../types";
import type { AppState } from "./AppContextDefinition";
import { publishVisibleTrails } from "./visibleTrails";

const trail = (id: string, fields: Partial<MVTTrail> = {}) =>
  ({ id, name: `Trail ${id}`, level: "S1", rating_average: 0, ...fields }) as MVTTrail;

const state = (visibleTrails: MVTTrail[], selectedTrail: MVTTrail | null = null) =>
  ({ visibleTrails, selectedTrail, trailFocusRequest: 3 }) as AppState;

describe("publishVisibleTrails", () => {
  // Guarantees an edited trail's card shows the edit: the tiles come back with
  // the same trail ids, which used to be taken for "nothing changed".
  it("takes the edited trails of an unchanged set", () => {
    const before = state([trail("a"), trail("b")]);
    const edited = [trail("a", { level: "S3", name: "Renamed" }), trail("b")];

    expect(publishVisibleTrails(before, edited).visibleTrails).toEqual(edited);
  });

  // Guarantees the selected trail's details show the edit too, without moving
  // the camera (the focus counter is what frames the selection).
  it("refreshes the selected trail without asking the map to frame it", () => {
    const before = state([trail("a"), trail("b")], trail("a"));
    const edited = trail("a", { rating_average: 4.5 });

    const after = publishVisibleTrails(before, [edited, trail("b")]);

    expect(after.selectedTrail).toEqual(edited);
    expect(after.trailFocusRequest).toBe(3);
  });

  // Guarantees the map's publish on every idle costs nothing when nothing
  // changed: same state object, so nothing re-renders.
  it("keeps the state when the same trails come back, in any order", () => {
    const before = state([trail("a"), trail("b")], trail("a"));

    expect(publishVisibleTrails(before, [trail("b"), trail("a")])).toBe(before);
  });

  // Guarantees a selected trail panned off screen stays selected as it was.
  it("keeps the selected trail when it is not on screen", () => {
    const selected = trail("z");
    const after = publishVisibleTrails(state([trail("a")], selected), [trail("b")]);

    expect(after.visibleTrails).toEqual([trail("b")]);
    expect(after.selectedTrail).toBe(selected);
  });
});
