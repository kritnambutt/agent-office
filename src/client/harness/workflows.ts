// Settings › Workflows: the ways of working the office picks a team from (docs/workflows.md). The built-in
// ones are read-only; admins save their own for the whole machine or for this floor, as JSON, and a saved
// one with a built-in's name takes its place.

import type { Net } from '../net';
import { store } from '../state';
import type { ServerMsg, Workflow, WorkflowScope } from '../../shared/protocol';
import { h } from '../ui/dom';

let list: Workflow[] | null = null;
let error = '';
let repaint: (() => void) | null = null;

/** The harness feeds every server message through here, so an open Workflows pane can take its list. */
export function routeWorkflowMessage(msg: ServerMsg) {
  if (msg.t !== 'workflow.list' && msg.t !== 'workflow.error') return;
  if (msg.floor !== store.floor) return;
  if (msg.t === 'workflow.list') ((list = msg.workflows), (error = ''));
  else error = msg.error;
  repaint?.();
}

const EXAMPLE: Workflow = {
  name: 'my-workflow',
  label: 'My workflow',
  about: 'What kind of job this is for.',
  keywords: ['words', 'in a goal'],
  shape: 'solo',
  roles: [
    { role: 'Developer', focus: 'Do the whole job and keep its context.', kind: 'build' },
    { role: 'Checker', focus: 'Check it against the goal and say PASS or FAIL.', kind: 'verify' },
  ],
  rounds: 2,
  guidance: 'How to think about this kind of job.',
};

/** The pane's elements. paint is Settings' own repaint, called when a new list comes in. */
export function workflowsPane(net: Net, paint: () => void): HTMLElement[] {
  repaint = paint;
  const floor = store.floor;
  if (!floor) return [h('h3', {}, 'Workflows'), h('p.hx-set-note', {}, 'Open a project to see its workflows.')];
  if (!list) {
    net.send({ t: 'workflow.list', floor });
    return [h('h3', {}, 'Workflows'), h('p.hx-set-note', {}, 'Loading…')];
  }
  let chosen = list[0];
  const text = h('textarea.hx-set-text', { spellcheck: 'false', rows: 18, 'aria-label': 'Workflow as JSON' }) as HTMLTextAreaElement;
  const note = h('p.hx-set-problems', { hidden: !error }, error);
  const show = (w: Workflow) => {
    chosen = w;
    const { source: _source, ...rest } = w;
    text.value = JSON.stringify(rest, null, 2);
    rows.forEach((r, i) => r.classList.toggle('on', list![i] === w));
    remove.hidden = !store.me.admin || chosen.source === 'built-in' || !chosen.source;
  };
  const rows = list.map((w) =>
    h('li', { onclick: () => show(w), tabindex: 0 }, h('b', {}, w.label), h('span', {}, `${w.shape} · ${w.roles.length} role${w.roles.length === 1 ? '' : 's'} · ${w.source ?? 'built-in'}`)),
  );
  const parse = (): Workflow | null => {
    try {
      return JSON.parse(text.value) as Workflow;
    } catch (e) {
      note.hidden = false;
      note.textContent = `That isn't JSON: ${(e as Error).message}`;
      return null;
    }
  };
  const save = (scope: WorkflowScope) => {
    const workflow = parse();
    if (workflow) net.send({ t: 'workflow.save', floor, scope, workflow });
  };
  const remove = h('button.btn', {
    type: 'button',
    onclick: () => chosen.source && chosen.source !== 'built-in' && net.send({ t: 'workflow.delete', floor, scope: chosen.source, name: chosen.name }),
  }, 'Delete');
  const copy = h('button.btn', {
    type: 'button',
    onclick: () => {
      const w = parse() ?? EXAMPLE;
      text.value = JSON.stringify({ ...w, source: undefined, name: `${w.name}-mine`.slice(0, 40), label: `${w.label} (mine)` }, null, 2);
    },
  }, 'Copy as new');
  const blank = h('button.btn', { type: 'button', onclick: () => (text.value = JSON.stringify(EXAMPLE, null, 2)) }, 'New');
  const actions = store.me.admin
    ? h('div.hx-set-actions', {}, blank, copy, remove,
        h('button.btn.primary', { type: 'button', onclick: () => save('machine') }, 'Save for this computer'),
        h('button.btn.primary', { type: 'button', onclick: () => save('floor') }, 'Save for this project'))
    : h('p.hx-set-note', {}, 'Admins can change them.');
  const out = [
    h('h3', {}, 'Workflows'),
    h('p.hx-set-note', {}, 'A workflow is a way of working on one kind of job: one worker who keeps the whole context, a small team, or a swarm, with a checker that can send the work back. The office picks one from what a goal says, and every worker in it gets its guidance. One you save with a built-in’s name replaces it.'),
    h('ul.hx-set-skills.hx-flows', {}, ...rows),
    text,
    note,
    actions,
  ];
  if (chosen) show(chosen);
  return out;
}

/** Forget the list when Settings closes, so the next open asks again. */
export function closeWorkflows() {
  list = null;
  error = '';
  repaint = null;
}
