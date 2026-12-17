// The harness's side: every floor (a project), and under the one you're on, its sessions (workers),
// the ones waiting on you first. Another floor shows how many are waiting there, and picking it goes
// there. The office only sends the workers of the floor you're on, so that's the one that opens out.

import type { Net } from '../net';
import { store } from '../state';
import type { FloorInfo, WorkerInfo } from '../../shared/protocol';
import { cloneLabel } from '../../shared/floors';
import { isAsleep } from '../../shared/status';
import { $, clip, h, STATUS_LABEL, timeAgo } from '../ui/dom';
import { modelBadge, providerLabel } from '../ui/provider';
import { byUrgency } from '../nextup';
import { waitingOnSomeone } from '../notify';

export interface SessionsDeps {
  net: Net;
  /** The session open on the right, if any. */
  selected(): string | null;
  open(id: string): void;
  /** The floor's project run, as a card under its name, if there's one to show. */
  run?(): HTMLElement | null;
}

/** What it's asking, doing or did, in a line. */
export function nowLine(w: WorkerInfo): string | undefined {
  if (w.lost) return 'Its worktree was deleted outside the office';
  if (w.status === 'needs_input') return w.activity ?? 'Waiting on an answer';
  if (isAsleep(w.status)) return 'Asleep: open it to wake it up';
  if (w.status === 'done') return w.task?.summary;
  return w.task?.summary ?? w.activity;
}

/** "3m", "2h", "now": how long it's been waiting on you, or how long ago it started. */
function when(w: WorkerInfo): string {
  const t = waitingOnSomeone(w) && w.waitingSince ? w.waitingSince : w.createdAt;
  return timeAgo(t).replace(' ago', '').replace('just now', 'now');
}

function session(w: WorkerInfo, deps: SessionsDeps): HTMLElement {
  const task = w.task?.name ?? w.title ?? (w.prompt ? clip(w.prompt, 60) : undefined);
  const badge = w.kind === 'agent' ? modelBadge(w.provider, w.model, w.effort, w.usage?.model) : undefined;
  const engine = w.kind === 'agent' ? `${providerLabel(w.provider, store.project)}${badge ? ` ${badge}` : ''}` : 'Shell';
  const now = nowLine(w);
  const on = deps.selected() === w.id;
  const state = STATUS_LABEL[w.status] ?? w.status;
  return h(
    'button.hx-session',
    {
      type: 'button',
      class: `${w.status}${waitingOnSomeone(w) ? ' waiting' : ''}${on ? ' on' : ''}`,
      'aria-current': on ? 'true' : undefined,
      title: `${w.name}, ${engine}: ${now ?? state}`,
      onclick: () => deps.open(w.id),
    },
    h('span.hx-s-status', { 'aria-label': state }),
    h('span.hx-s-text', {}, h('span.hx-s-task', {}, task ?? w.name), h('span.hx-s-sub', {}, now ?? `${w.name}, ${engine}`)),
    h('span.hx-s-when', {}, when(w)),
  );
}

const CARET = '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M7.5 5l5 5-5 5"/></svg>';

function floorRow(f: FloorInfo, deps: SessionsDeps): HTMLElement {
  const here = f.id === store.floor;
  const caret = h('span.hx-f-caret');
  caret.innerHTML = CARET;
  const head = h(
    'button.hx-floor',
    {
      type: 'button',
      class: here ? 'here' : '',
      disabled: !!f.cloning,
      'aria-expanded': here ? 'true' : 'false',
      onclick: () => {
        if (!here) deps.net.send({ t: 'floor.go', floor: f.id });
      },
    },
    caret,
    h('span.hx-f-name', {}, f.name),
    f.cloning ? h('small', {}, cloneLabel(f.clone)) : f.waiting ? h('span.hx-f-waiting', { title: `${f.waiting} waiting on you` }, String(f.waiting)) : null,
  );
  if (!here) return h('div.hx-f', {}, head);
  const list = byUrgency(store.workers.values());
  const p = store.project;
  return h(
    'div.hx-f.here',
    {},
    head,
    p ? h('p.hx-f-meta', {}, [p.branch, f.repo ?? p.dir].filter(Boolean).join('  ')) : null,
    deps.run?.() ?? null,
    list.length ? h('div.hx-sessions', {}, ...list.map((w) => session(w, deps))) : h('p.hx-f-empty', {}, 'No sessions yet.'),
  );
}

export function renderSessions(deps: SessionsDeps) {
  const box = $('hx-floors');
  if (!store.floors.length) return box.replaceChildren(h('p.hx-f-empty', {}, 'No projects yet. Add one from Agent Office (3D).'));
  box.replaceChildren(...store.floors.map((f) => floorRow(f, deps)));
}
