// What's going on inside a worker, under its row in the workers list: the subagents it has spawned,
// then its latest tool calls and the hooks that ran (see server/workers/inside.ts).
import type { InsideEvent, WorkerInfo } from '../../shared/protocol';
import { isAsleep } from '../../shared/status';
import { h } from './dom';
import './inside.css';

const ICON: Record<InsideEvent['kind'], string> = { tool: '🔧', hook: '🪝', agent: '🤖' };
/** How many of its latest feed lines a worker's row shows. */
const FEED_SHOWN = 4;

/** The rows for `w` (the 3D office's list and the 2D view's cards both show them), or null when nothing is going on inside it (or it's asleep). */
export function insideRows(w: WorkerInfo): HTMLElement | null {
  if (isAsleep(w.status)) return null;
  const subs = w.subagents ?? [];
  const feed = (w.feed ?? []).slice(-FEED_SHOWN);
  if (!subs.length && !feed.length) return null;
  const typeOf = new Map(subs.map((s) => [s.id, s.type]));
  return h(
    'div.inside',
    {},
    ...subs.map((s) =>
      h('div.sub-agent', { class: s.status, title: s.task ?? '' }, h('span.who', {}, `🤖 ${s.type}`), h('span.what', {}, s.status === 'done' ? `done · ${s.tools} tool calls` : (s.activity ?? s.task ?? 'starting…'))),
    ),
    ...feed.map((e) => {
      // A subagent's own tool call says whose it is; its coming and going already names it.
      const whose = e.kind !== 'agent' && e.agent ? typeOf.get(e.agent) : undefined;
      return h('div.feed', { class: e.ok === false ? `${e.kind} bad` : e.kind }, `${ICON[e.kind]} ${whose ? `${whose} › ` : ''}${e.text}`);
    }),
  );
}
