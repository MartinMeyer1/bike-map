import { MVTTrail } from "../types";
import { AppState } from "./AppContextDefinition";

/**
 * The trails the map just rendered, published to the sidebar.
 *
 * The map publishes on every idle, mostly with the same trails, so an
 * unchanged list keeps the state as is and spares the sidebar a re-render.
 * Unchanged means same records, not just same ids: an edited trail comes back
 * from the tiles under its old id. The selected trail is refreshed from the
 * tiles too -- also replacing the stub a `?trail=` link selects before its
 * tiles load -- without touching the focus counter, so the camera stays put.
 */
export function publishVisibleTrails(
  state: AppState,
  trails: MVTTrail[],
): AppState {
  const current = new Map(state.visibleTrails.map((t) => [t.id, t]));
  const unchanged =
    current.size === trails.length &&
    trails.every((t) => sameTrail(current.get(t.id), t));

  if (unchanged) return state;

  const selectedId = state.selectedTrail?.id;
  const selected = trails.find((t) => t.id === selectedId);

  return {
    ...state,
    visibleTrails: trails,
    selectedTrail:
      selected && !sameTrail(state.selectedTrail ?? undefined, selected)
        ? selected
        : state.selectedTrail,
  };
}

// Records built by convertMVTPropertiesToTrail, so with the same key order.
function sameTrail(a: MVTTrail | undefined, b: MVTTrail): boolean {
  return a !== undefined && JSON.stringify(a) === JSON.stringify(b);
}
