// Where the tour's camera looks at something from. Pure numbers, so the tests can check it stays indoors.

export interface Pt3 {
  x: number;
  y: number;
  z: number;
}

/** The room the camera has to stay inside: its floor's bounds and how high its walls are (see MapPlan). */
export interface Room {
  bounds: { minX: number; maxX: number; minZ: number; maxZ: number };
  height: number;
}

export interface Shot {
  from: Pt3;
  look: Pt3;
}

/** How far the camera keeps from the walls and the ceiling. */
const MARGIN = 1.5;
const clamp = (v: number, lo: number, hi: number) => (lo > hi ? (lo + hi) / 2 : Math.max(lo, Math.min(hi, v)));

/**
 * The shot of `at`: from `back` meters towards the middle of the room and `up` above it (so a board on
 * a wall is seen from in front, and a desk from the open floor rather than from behind a wall), kept
 * inside the room. It looks a little under `at`, which puts `at` in the top half of the screen, clear
 * of the tour's card along the bottom.
 */
export function shotFor(at: Pt3, room: Room, { back = 6.5, up = 3.4 }: { back?: number; up?: number } = {}): Shot {
  const { minX, maxX, minZ, maxZ } = room.bounds;
  let dx = (minX + maxX) / 2 - at.x;
  let dz = (minZ + maxZ) / 2 - at.z;
  let far = Math.hypot(dx, dz);
  // In the middle of the room there's no "towards the middle": from the south, like the default view of a map.
  if (far < 0.5) {
    dx = 0;
    dz = 1;
    far = 1;
  }
  const from = {
    x: clamp(at.x + (dx / far) * back, minX + MARGIN, maxX - MARGIN),
    y: clamp(at.y + up, 1.2, room.height - MARGIN),
    z: clamp(at.z + (dz / far) * back, minZ + MARGIN, maxZ - MARGIN),
  };
  // The steeper it looks down, the less it has to aim under the thing to lift it up the screen.
  const flat = Math.hypot(from.x - at.x, from.z - at.z);
  return { from, look: { x: at.x, y: at.y - Math.max(0.2, flat * 0.16), z: at.z } };
}
