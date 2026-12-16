/**
 * The office's workers as people: on the office's own map every worker at a desk, every board agent
 * and every subagent wears a low-poly person (see world/character/figure.ts) over the little Worker
 * it is, a different one for each, who acts out what the worker is doing. A map that dresses its workers its own way (the castle's peasants) keeps them as they are.
 */
import type { Ctx } from '../../core/context';
import type { Parts } from '../../core/parts';
import { store } from '../../state';
import { figureOf, updateFigures, type Worker } from '../../world/character';

/** How big a subagent is next to the worker that spawned it. */
const SUBAGENT_SIZE = 0.72;

export function installFigures(ctx: Ctx, parts: Pick<Parts, 'views' | 'worlds'>) {
  const people = () => parts.worlds.plan().agents.outfit === 'none';
  ctx.ticks.add('others', ({ dt, t }) => {
    if (people()) {
      for (const [id, v] of parts.views.workerViews) {
        const f = figureOf(v.model, id);
        f.standing = !!parts.worlds.plan().byId.get(v.deskId)?.station;
        f.action = store.workers.get(id)?.action;
      }
      for (const a of parts.worlds.idleAgents()) figureOf(a.model, a.view.def.id).standing = true;
    }
    updateFigures(dt, t);
  });
  return {
    /** Dresses a Worker that isn't at a desk of its own (a subagent) as a smaller person on its feet, picked by `seed`. */
    dress(model: Worker, seed: string) {
      if (!people()) return;
      const f = figureOf(model, seed);
      f.standing = true;
      f.size = SUBAGENT_SIZE;
    },
  };
}
