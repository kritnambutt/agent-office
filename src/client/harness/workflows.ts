// Settings › Workflows: the ways of working the office picks a team from (docs/workflows.md). The built-in
// ones can't be deleted; admins edit one in the form (workflow-form.ts) and save it for the whole machine
// or for this floor, and a saved one with a built-in's name takes its place.

import type { Net } from '../net';
import { store } from '../state';
import type { ServerMsg, Workflow, WorkflowScope } from '../../shared/protocol';
import { stagesOf } from '../../shared/project';
import { h } from '../ui/dom';
import { workflowForm } from './workflow-form';

let list: Workflow[] | null = null;
let error = '';
let repaint: (() => void) | null = null;
/** The open pane's answer to a design or an error, without painting it again (which would drop edits). */
let told: ((msg: ServerMsg) => void) | null = null;

/** The harness feeds every server message through here, so an open Workflows pane can take its list. */
export function routeWorkflowMessage(msg: ServerMsg) {
  if (msg.t !== 'workflow.list' && msg.t !== 'workflow.error' && msg.t !== 'workflow.design') return;
  if (msg.floor !== store.floor) return;
  if (msg.t === 'workflow.list') {
    list = msg.workflows;
    error = '';
    return repaint?.();
  }
  if (msg.t === 'workflow.error') error = msg.error;
  if (told) told(msg);
  else repaint?.();
}

const EXAMPLE: Workflow = {
  name: 'my-workflow',
  label: 'My workflow',
  about: 'What kind of job this is for.',
  keywords: ['words', 'in a goal'],
  shape: 'stages',
  roles: [
    { role: 'Interviewer', focus: 'Ask me what I want until it is clear, then write it down.', kind: 'plan', stage: 'Grill me', ask: true },
    { role: 'Developer', focus: 'Do the work from what we agreed.', kind: 'build', stage: 'Build' },
    { role: 'Checker', focus: 'Check it against what we agreed and say PASS or FAIL.', kind: 'verify', stage: 'Check' },
  ],
  rounds: 2,
  guidance: 'How to think about this kind of job.',
};

/** The workflow open in the editor, by name, so a new list keeps it open. */
let open: string | null = null;

/** The pane's elements. paint is Settings' own repaint, called when a new list comes in. */
export function workflowsPane(net: Net, paint: () => void): HTMLElement[] {
  repaint = paint;
  const floor = store.floor;
  if (!floor) return [h('h3', {}, 'Workflows'), h('p.hx-set-note', {}, 'Open a project to see its workflows.')];
  if (!list) {
    net.send({ t: 'workflow.list', floor });
    return [h('h3', {}, 'Workflows'), h('p.hx-set-note', {}, 'Loading…')];
  }
  const all = list;
  let chosen = all.find((w) => w.name === open) ?? all[0];
  const admin = !!store.me.admin;
  const form = workflowForm(!admin);
  const note = h('p.hx-set-problems', { hidden: !error }, error);
  // Ask a model to write a workflow, or change the one open: it lands in the form, unsaved.
  const askText = h('textarea.hx-set-input.hx-wf-ask', { rows: 2, maxlength: 4000, 'aria-label': 'Ask AI about workflows',
    placeholder: 'e.g. A workflow for editing YouTube videos: script, rough cut, captions, music. Or: drop the code review stage and add a design stage after the spec.' }) as HTMLTextAreaElement;
  const aiNote = h('p.hx-set-note', { hidden: true });
  const design = (change: boolean) => {
    const ask = askText.value.trim();
    if (!ask) return askText.focus();
    const current = form.value();
    aiNote.hidden = false;
    aiNote.textContent = change ? 'Changing this workflow…' : 'Writing a workflow…';
    note.hidden = true;
    net.send({ t: 'workflow.design', floor, ask, ...(change && typeof current !== 'string' ? { workflow: current } : {}) });
  };
  told = (msg) => {
    if (msg.t === 'workflow.design') {
      form.load(msg.workflow);
      aiNote.hidden = false;
      aiNote.textContent = `${msg.why} Read it, change what you like, then save.`;
    } else if (msg.t === 'workflow.error') {
      aiNote.hidden = true;
      note.hidden = false;
      note.textContent = msg.error;
    }
  };
  const ai = admin
    ? h('div.hx-wf-ai', {}, h('b', {}, 'Ask AI'), askText, h('div.hx-set-actions', {}, aiNote,
        h('button.btn', { type: 'button', onclick: () => design(true), title: 'Changes the workflow open below as you ask' }, 'Change this one'),
        h('button.btn', { type: 'button', onclick: () => design(false), title: 'Writes a new workflow for this kind of job' }, 'Write a new one')))
    : h('span', { hidden: true });
  const show = (w: Workflow) => {
    chosen = w;
    open = w.name;
    form.load(w);
    rows.forEach((r, i) => r.classList.toggle('on', all[i] === w));
    remove.hidden = !admin || chosen.source === 'built-in' || !chosen.source;
  };
  const kind = (w: Workflow) => (w.shape === 'stages' ? `${stagesOf(w.roles).length} stages` : `${w.shape} · ${w.roles.length} role${w.roles.length === 1 ? '' : 's'}`);
  const rows = all.map((w) => h('li', { onclick: () => show(w), tabindex: 0 }, h('b', {}, w.label), h('span', {}, `${kind(w)} · ${w.source ?? 'built-in'}`)));
  const save = (scope: WorkflowScope) => {
    const workflow = form.value();
    if (typeof workflow === 'string') return void ((note.hidden = false), (note.textContent = workflow));
    open = workflow.name;
    net.send({ t: 'workflow.save', floor, scope, workflow });
  };
  const remove = h('button.btn', {
    type: 'button',
    onclick: () => chosen.source && chosen.source !== 'built-in' && net.send({ t: 'workflow.delete', floor, scope: chosen.source, name: chosen.name }),
  }, 'Delete');
  const copy = h('button.btn', {
    type: 'button',
    onclick: () => {
      const w = form.value();
      const from = typeof w === 'string' ? EXAMPLE : w;
      form.load({ ...from, name: `${from.name}-mine`.slice(0, 40), label: `${from.label} (mine)` });
    },
  }, 'Copy as new');
  const blank = h('button.btn', { type: 'button', onclick: () => form.load(EXAMPLE) }, 'New');
  const actions = admin
    ? h('div.hx-set-actions', {}, blank, copy, remove,
        h('button.btn.primary', { type: 'button', onclick: () => save('machine') }, 'Save for this computer'),
        h('button.btn.primary', { type: 'button', onclick: () => save('floor') }, 'Save for this project'))
    : h('p.hx-set-note', {}, 'Admins can change them.');
  const out = [
    h('h3', {}, 'Workflows'),
    h('p.hx-set-note', {}, 'A workflow is how one kind of job is done: stages one after another (grill me, spec, plan, build, check, review…), one worker who keeps the whole context, a small team, or a swarm. The office picks one from what a goal says, or you choose it when you start a team. One you save with a built-in’s name replaces it.'),
    h('ul.hx-set-skills.hx-flows', {}, ...rows),
    ai,
    form.element,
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
  told = null;
}
