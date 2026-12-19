// Settings › Workflows: the ways of working the office picks a team from (docs/workflows.md). Each is
// shown as its diagram; Open editor draws and changes it in the workflow editor (flow-editor/), with a
// chat that changes it for you. The built-in ones can't be deleted; admins save their own for the
// whole machine or for this floor, and a saved one with a built-in's name takes its place.

import type { Net } from '../net';
import { store } from '../state';
import type { ServerMsg, Workflow } from '../../shared/protocol';
import { stagesOf } from '../../shared/project';
import { h } from '../ui/dom';
import { flowCanvas } from './flow-editor/canvas';
import { fromWorkflow, starter } from './flow-editor/graph';
import { openFlowEditor, type FlowEditor } from './flow-editor';
import './workflows.css';

let list: Workflow[] | null = null;
let error = '';
let repaint: (() => void) | null = null;
let editor: FlowEditor | null = null;

/** The harness feeds every server message through here, so an open Workflows pane can take its list. */
export function routeWorkflowMessage(msg: ServerMsg) {
  if (msg.t !== 'workflow.list' && msg.t !== 'workflow.error' && msg.t !== 'workflow.design') return;
  if (msg.floor !== store.floor) return;
  editor?.receive(msg);
  if (msg.t === 'workflow.list') {
    list = msg.workflows;
    error = '';
    return repaint?.();
  }
  if (msg.t === 'workflow.error' && !editor) {
    error = msg.error;
    repaint?.();
  }
}

/** The workflow chosen in the list, by name, so a new list keeps it chosen. */
let open: string | null = null;

function edit(net: Net, floor: string, workflow: Workflow) {
  editor = openFlowEditor(net, { floor, workflow, admin: !!store.me.admin, onClose: () => (editor = null) });
}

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
  const admin = !!store.me.admin;
  const chosen = all.find((w) => w.name === open) ?? all[0];
  const kind = (w: Workflow) => (w.shape === 'stages' ? `${stagesOf(w.roles).length} stages` : `${w.shape} · ${w.roles.length} role${w.roles.length === 1 ? '' : 's'}`);
  const rows = all.map((w) =>
    h('li', { class: w === chosen ? 'on' : '', tabindex: 0, onclick: () => ((open = w.name), paint()), ondblclick: () => edit(net, floor, w) },
      h('b', {}, w.label), h('span', {}, `${kind(w)} · ${w.source ?? 'built-in'}`)));
  const copy = (w: Workflow): Workflow => ({ ...structuredClone(w), name: `${w.name}-mine`.slice(0, 40), label: `${w.label} (mine)`.slice(0, 60), source: undefined });

  const out: HTMLElement[] = [
    h('h3', {}, 'Workflows'),
    h('p.hx-set-note', {}, 'A workflow is how one kind of job is done, drawn as a diagram: steps one after another (grill me, spec, plan, build, check, review…), checks and your approvals with arrows that go back, or one worker, a small team or a swarm. The office picks one from what a goal says, or you choose it when you start a team. One you save with a built-in’s name replaces it.'),
    h('p.hx-set-problems', { hidden: !error }, error),
    h('ul.hx-set-skills.hx-flows', {}, ...rows),
  ];
  if (chosen) {
    const graph = fromWorkflow(chosen);
    const preview = flowCanvas(() => graph, { before() {}, changed() {}, select() {}, edit() {} }, true);
    out.push(
      h('div.hx-wf-head', {}, h('div', {}, h('b', {}, chosen.label), h('p.hx-set-note', {}, chosen.about)),
        h('button.btn.primary', { type: 'button', onclick: () => edit(net, floor, chosen) }, admin ? 'Open editor' : 'View diagram')),
      h('div.hx-wf-preview', { title: 'Double-click a workflow, or press Open editor, to change it' }, preview.element),
      admin
        ? h('div.hx-set-actions', {},
            h('button.btn', { type: 'button', onclick: () => edit(net, floor, starter()) }, 'New workflow'),
            h('button.btn', { type: 'button', onclick: () => edit(net, floor, copy(chosen)) }, 'Copy as new'),
            chosen.source && chosen.source !== 'built-in'
              ? h('button.btn', { type: 'button', onclick: () => net.send({ t: 'workflow.delete', floor, scope: chosen.source as 'machine' | 'floor', name: chosen.name }) }, 'Delete')
              : '')
        : h('p.hx-set-note', {}, 'Admins can change them.'),
    );
  }
  return out;
}

/** Forget the list when Settings closes, so the next open asks again. */
export function closeWorkflows() {
  list = null;
  error = '';
  repaint = null;
}
