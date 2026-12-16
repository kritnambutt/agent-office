// The building overview: every floor's workers, with what each has been through (see insight.ts),
// for whoever has the overview open. They're told again, a moment after anything changes.
import { Insight } from '../../insight.js';
import type { OverviewClientMsg, OverviewFloor, WorkerInfo } from '../../../shared/protocol.js';
import type { Ctx } from '../../office/context.js';
import type { Client } from '../../office/client.js';
import type { FeatureHooks, HandlerMap } from './types.js';

/** How long changes are gathered up before the watchers are told: workers change with every tool call. */
const SEND_AFTER_MS = 400;

/** Everyone who has the overview open. */
const watching = new WeakSet<Client>();
/** Each office's own: what its workers have been through, and the next telling, once one is due. */
const offices = new WeakMap<Ctx, { insight: Insight; timer?: NodeJS.Timeout }>();

function officeOf(ctx: Ctx) {
  let o = offices.get(ctx);
  if (!o) offices.set(ctx, (o = { insight: new Insight() }));
  return o;
}

const snapshot = (ctx: Ctx): OverviewFloor[] => [...ctx.floors.values()].map((f) => ({ floor: f.id, workers: officeOf(ctx).insight.view(f.workers.list()) }));

/** A worker changed, or left (then just its id): it's noted, and the watchers hear in a moment. */
export function overviewChanged(ctx: Ctx, w: WorkerInfo | string) {
  const o = officeOf(ctx);
  if (typeof w === 'string') o.insight.onWorkerGone(w);
  else o.insight.onWorker(w);
  o.timer ??= setTimeout(() => {
    o.timer = undefined;
    const watchers = [...ctx.clients.values()].filter((c) => watching.has(c));
    if (!watchers.length) return;
    const floors = snapshot(ctx);
    for (const c of watchers) ctx.sendTo(c, { t: 'overview', floors });
  }, SEND_AFTER_MS);
  // Never what keeps a closing office up.
  o.timer.unref();
}

export const overviewHandlers = {
  'overview.watch'(ctx, c, msg) {
    if (msg.on !== true) return void watching.delete(c);
    watching.add(c);
    ctx.sendTo(c, { t: 'overview', floors: snapshot(ctx) });
  },
} satisfies HandlerMap<OverviewClientMsg>;

export const overviewHooks: FeatureHooks = {
  closed(_ctx, c) {
    watching.delete(c);
  },
};
