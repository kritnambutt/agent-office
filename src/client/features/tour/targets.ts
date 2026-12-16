// Where in the building a step's camera goes (see WorldTarget): worked out from the floor's map and
// which desks have someone at them. Pure, so the tests can check every map has somewhere to look at.

import type { DeskDef } from '../../../shared/layout';
import type { MapPlan } from '../../../shared/maps/types';
import type { Pt3 } from './shot';
import type { WorldTarget } from './steps';

/** What a step's camera went to: the spot, and what it turned out to be (a step about a worker falls back on a free desk). */
export interface Spot {
  at: Pt3;
  is: WorldTarget;
}

/** A desk a worker can be hired at: not a board agent's kiosk, a meeting chair or an overflow bean bag. */
const hireable = (d: DeskDef) => !d.station && !d.room && !d.beanbag;

/** How high above the floor each kind of thing is looked at: a desk's top, a worker's head. */
const HEIGHT = { desk: 0.9, worker: 1.25, meeting: 0.8 } as const;

const inside = (plan: MapPlan, d: { x: number; z: number }) => d.x >= plan.bounds.minX && d.x <= plan.bounds.maxX && d.z >= plan.bounds.minZ && d.z <= plan.bounds.maxZ;

/**
 * The spot for `target` on the floor `plan` maps, where `taken` are the desks with a worker at them.
 * Null when the floor has nothing of the kind (a map of its own with no meeting room, say).
 */
export function spotFor(target: WorldTarget, plan: MapPlan, taken: ReadonlySet<string>): Spot | null {
  const desks = plan.desks.filter((d) => hireable(d) && inside(plan, d));
  const free = desks.find((d) => !taken.has(d.id));
  const freeSpot = (): Spot | null => (free ? { at: { x: free.x, y: HEIGHT.desk, z: free.z }, is: 'desk' } : null);
  switch (target) {
    case 'desk':
      return freeSpot();
    case 'worker': {
      const busy = desks.find((d) => taken.has(d.id));
      return busy ? { at: { x: busy.x, y: HEIGHT.worker, z: busy.z }, is: 'worker' } : freeSpot();
    }
    case 'meeting': {
      const middle = plan.council ?? centre(plan.meeting);
      return middle ? { at: { x: middle.x, y: HEIGHT.meeting, z: middle.z }, is: 'meeting' } : null;
    }
    case 'pulls': {
      const b = plan.boards.pulls;
      return b ? { at: { x: b.x, y: b.y, z: b.z }, is: 'pulls' } : null;
    }
  }
}

/** The middle of some places (the meeting room's chairs, round its table). */
function centre(places: readonly { x: number; z: number }[]): { x: number; z: number } | null {
  if (!places.length) return null;
  const n = places.length;
  return { x: places.reduce((s, p) => s + p.x, 0) / n, z: places.reduce((s, p) => s + p.z, 0) / n };
}
