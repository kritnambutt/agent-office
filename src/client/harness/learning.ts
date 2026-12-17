// Settings › Learning: what the office has learned on this floor (docs/learning.md). It keeps the mistakes
// its runs made, and their lessons go into the briefs of later runs; admins write a mistake down, set one
// aside, and have a skill rewritten from them, either live at once on trial (Keep or Undo) or only once a
// judge finds the rewrite beats what's live on those mistakes.

import type { Net } from '../net';
import { store } from '../state';
import type { LearnSkill, LearnState, ServerMsg, SkillVersion, WorkflowScope } from '../../shared/protocol';
import { h, timeAgo } from '../ui/dom';

let state: LearnState | null = null;
let error = '';
let repaint: (() => void) | null = null;

/** The harness feeds every server message through here, so an open Learning pane can take its state. */
export function routeLearnMessage(msg: ServerMsg) {
  if (msg.t !== 'learn.state' && msg.t !== 'learn.error') return;
  if (msg.floor !== store.floor) return;
  if (msg.t === 'learn.state') ((state = msg.state), (error = ''));
  else error = msg.error;
  repaint?.();
}

const KIND: Record<string, string> = { 'verify-fail': 'Checker said FAIL', 'run-failed': 'Run ended failing', note: 'Written down' };

/** One line on how a rewrite did against what was live. */
export function evalLine(v: SkillVersion): string {
  if (!v.eval) return '';
  const e = v.eval;
  const word = e.verdict === 'better' ? 'better' : e.verdict === 'worse' ? 'worse' : 'no better';
  return `Judged ${word}: won ${e.wins}, lost ${e.losses}, tied ${e.ties} of ${e.cases}`;
}

function versionRow(net: Net, floor: string, scope: WorkflowScope, skill: LearnSkill, v: SkillVersion, live: SkillVersion | undefined): HTMLElement {
  const use = (n: number, label: string, primary = false) =>
    h(primary ? 'button.btn.primary' : 'button.btn', { type: 'button', onclick: () => net.send({ t: 'learn.use', floor, scope, skill: skill.name, n }) }, label);
  const actions: HTMLElement[] = [];
  if (store.me.admin) {
    if (v.status === 'trial') {
      actions.push(use(v.n, 'Keep', true));
      const before = skill.versions.find((x) => x.status === 'old');
      if (before) actions.push(use(before.n, 'Undo'));
    } else if (v.status === 'candidate') actions.push(use(v.n, 'Use this one'));
    else if (v.status === 'old' && live?.status !== 'trial') actions.push(use(v.n, 'Go back to this'));
  }
  return h('li.hx-learn-version', {},
    h('b', {}, `v${v.n} · ${v.status}`),
    h('span', {}, [v.note || '—', v.by, timeAgo(v.at)].join(' · ')),
    v.eval ? h('span', {}, evalLine(v)) : null,
    ...(v.eval?.notes ?? []).slice(0, 3).map((n) => h('span.hx-learn-why', {}, n)),
    actions.length ? h('div.hx-set-actions', {}, ...actions) : null,
  );
}

function skillBlock(net: Net, floor: string, scope: WorkflowScope, skill: LearnSkill, busy: boolean, open: boolean): HTMLElement {
  const live = skill.versions.find((v) => v.status === 'live' || v.status === 'trial');
  const revise = (mode: 'trial' | 'eval', label: string, primary = false) =>
    h(primary ? 'button.btn.primary' : 'button.btn', { type: 'button', disabled: busy || !open, onclick: () => net.send({ t: 'learn.revise', floor, scope, skill: skill.name, mode }) }, label);
  return h('li', {},
    h('b', {}, skill.name),
    h('span', {}, `${skill.description} · ${skill.from}${skill.versions.length ? ` · ${skill.versions.length} version${skill.versions.length === 1 ? '' : 's'}` : ''}`),
    skill.versions.length ? h('ul.hx-learn-versions', {}, ...skill.versions.map((v) => versionRow(net, floor, scope, skill, v, live))) : null,
    store.me.admin ? h('div.hx-set-actions', {}, revise('trial', 'Rewrite and try now'), revise('eval', 'Rewrite and test first', true)) : null,
  );
}

/** The pane's elements. paint is Settings' own repaint, called when new state comes in. */
export function learningPane(net: Net, paint: () => void): HTMLElement[] {
  repaint = paint;
  const floor = store.floor;
  if (!floor) return [h('h3', {}, 'Learning'), h('p.hx-set-note', {}, 'Open a project to see what the office has learned on it.')];
  if (!state) {
    net.send({ t: 'learn.get', floor });
    return [h('h3', {}, 'Learning'), h('p.hx-set-note', {}, 'Loading…')];
  }
  const s = state;
  const open = s.cases.filter((k) => !k.dismissed);
  const note = h('input.hx-set-input', { type: 'text', placeholder: 'A mistake to remember, like “Run the tests before saying done”', 'aria-label': 'A mistake to remember' }) as HTMLInputElement;
  const add = () => {
    const text = note.value.trim();
    if (text) net.send({ t: 'learn.note', floor, text });
  };
  note.addEventListener('keydown', (e) => e.key === 'Enter' && add());
  const cases = open.length
    ? h('ul.hx-set-skills', {}, ...open.slice(0, 30).map((k) =>
        h('li', {},
          h('b', {}, k.lesson || '(no lesson yet)'),
          h('span', {}, [KIND[k.kind] ?? k.kind, k.by, k.workflow, timeAgo(k.at)].filter(Boolean).join(' · ')),
          k.goal ? h('span', {}, `Goal: ${k.goal.slice(0, 160)}`) : null,
          store.me.admin ? h('div.hx-set-actions', {}, h('button.btn', { type: 'button', onclick: () => net.send({ t: 'learn.dismiss', floor, id: k.id }) }, 'Set aside')) : null,
        )))
    : h('p.hx-set-note', {}, 'Nothing yet. When a checker says FAIL, the office keeps it here.');
  const busy = !!s.busy;
  const skills = (scope: WorkflowScope, list: LearnSkill[]) =>
    list.length ? h('ul.hx-set-skills.hx-learn-skills', {}, ...list.map((k) => skillBlock(net, floor, scope, k, busy, open.length > 0))) : h('p.hx-set-note', {}, 'None.');
  const out: (HTMLElement | null)[] = [
    h('h3', {}, 'Learning'),
    h('p.hx-set-note', {}, 'The mistakes runs made here, and the lesson from each. Lessons go into the briefs of later runs of the same workflow. A skill can be rewritten from them as a whole, not added to: try it now and keep or undo it, or have it judged on these mistakes first and made live only if it’s better.'),
    s.busy ? h('p.hx-set-note.hx-learn-busy', {}, `${s.busy}…`) : null,
    h('p.hx-set-problems', { hidden: !error }, error),
    h('h3', {}, `Mistakes kept (${open.length})`),
    cases,
    store.me.admin ? h('div.hx-set-actions', {}, note, h('button.btn', { type: 'button', onclick: add }, 'Write it down')) : null,
    h('h3', {}, 'Skills on this computer'),
    skills('machine', s.machine),
    h('h3', {}, 'Skills in this project'),
    skills('floor', s.floor),
  ];
  return out.filter((e): e is HTMLElement => !!e);
}

/** Forget the state when Settings closes, so the next open asks again. */
export function closeLearning() {
  state = null;
  error = '';
  repaint = null;
}
