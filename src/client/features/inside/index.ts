/**
 * The agents a worker spawns inside its own session (subagents, a swarm), standing behind its chair
 * for as long as they work: small, in their parent's color, each with its type and status over its
 * head (what each is on is in the workers list, see ui/inside.ts). They come and go with `WorkerInfo.subagents` (see server/workers/inside.ts).
 */
import * as THREE from 'three';
import type { SubAgent } from '../../../shared/protocol';
import { isAsleep } from '../../../shared/status';
import type { Ctx } from '../../core/context';
import { store } from '../../state';
import { Worker } from '../../world/character';

/** How many stand behind one desk: the rest are only in the workers list. */
const MAX_SHOWN = 9;
const PER_ROW = 3;
const SIZE = 0.62;

interface Mini {
  model: Worker;
  deskId: string;
  /** Its place behind the desk, kept for as long as it's there. */
  slot: number;
  status: SubAgent['status'] | '';
}

export interface InsideDeps {
  /** Dresses a subagent's Worker as a person, where the office's workers are people (see features/figures). */
  dress(model: Worker, seed: string): void;
}

export function installInside(ctx: Ctx, deps: InsideDeps) {
  /** By worker id and subagent id. */
  const minis = new Map<string, Mini>();
  const at = new THREE.Vector3();

  function sync() {
    const world = ctx.world();
    const seen = new Set<string>();
    for (const w of store.workers.values()) {
      const desk = world.desks.get(w.deskId);
      if (!desk || isAsleep(w.status)) continue;
      for (const s of w.subagents ?? []) {
        const key = `${w.id}:${s.id}`;
        let m = minis.get(key);
        if (!m) {
          const taken = new Set([...minis.values()].filter((o) => o.deskId === w.deskId).map((o) => o.slot));
          const slot = Array.from({ length: MAX_SHOWN }, (_, i) => i).find((i) => !taken.has(i));
          if (slot === undefined) continue;
          const model = new Worker(s.type.length > 16 ? `${s.type.slice(0, 15)}…` : s.type, w.color);
          model.setCostume(store.theme.active);
          model.root.scale.setScalar(SIZE);
          // Behind the chair, in rows of three, facing the desk like their parent. The desk's own
          // frame isn't the same on every map, so the spot is worked out on the floor and brought into it.
          const { x, z, rotY } = desk.def;
          const back = 1.75 + Math.floor(slot / PER_ROW) * 0.7;
          const side = ((slot % PER_ROW) - (PER_ROW - 1) / 2) * 0.72;
          desk.group.updateWorldMatrix(true, false);
          const floorY = desk.group.getWorldPosition(at).y;
          at.set(x + Math.sin(rotY) * back + Math.cos(rotY) * side, floorY, z + Math.cos(rotY) * back - Math.sin(rotY) * side);
          model.root.position.copy(desk.group.worldToLocal(at));
          model.root.rotation.y = desk.seatAnchor.rotation.y;
          desk.group.add(model.root);
          deps.dress(model, key);
          m = { model, deskId: w.deskId, slot, status: '' };
          minis.set(key, m);
        }
        seen.add(key);
        if (s.status === m.status) continue;
        // Only its status shows over its head (a card each would hide the room): what it's on is in the workers list.
        m.model.setStatus(s.status, false);
        if (s.status === 'done' && m.status) m.model.celebrate();
        m.status = s.status;
      }
    }
    for (const [key, m] of minis) {
      if (seen.has(key)) continue;
      m.model.root.removeFromParent();
      m.model.dispose();
      minis.delete(key);
    }
  }
  store.on('workers', sync);
  store.on('theme', () => {
    for (const m of minis.values()) m.model.setCostume(store.theme.active);
  });
  ctx.ticks.add('others', ({ dt, t }) => {
    for (const m of minis.values()) m.model.update(dt, t);
  });
}
