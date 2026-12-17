// The project run on this floor (a team, a swarm or a stages workflow started with "Team"): a card
// down the side under the project's name says where it stands, lit when a stage waits for you, and
// opens a window with the stages, each role's handoff, the flowchart, and Approve / Send back.

import type { Net } from '../net';
import { store } from '../state';
import { roleStage } from '../../shared/project';
import type { ProjectRun, ServerMsg } from '../../shared/protocol';
import { h, openModal, STATUS_LABEL, type Modal } from '../ui/dom';
import { flowchart } from '../ui/flowchart';
import { approvalBox, stageStates, stagesTrack } from '../ui/stages';
import './run.css';

let run: ProjectRun | null = null;
/** A finished run the person closed the card of. */
let dismissed: string | null = null;
let win: { modal: Modal; paint: () => void } | null = null;

/** Asks the office for this floor's run (on connecting, and on another floor). */
export function inspectRun(net: Net) {
  run = null;
  if (store.floor) net.send({ t: 'project.inspect', floor: store.floor });
}

/** The harness feeds every server message through here; changed repaints the side. */
export function routeRunMessage(msg: ServerMsg, changed: () => void) {
  if ((msg.t !== 'project.info' && msg.t !== 'project.run') || msg.floor !== store.floor) return;
  const next = msg.run ?? null;
  run = next;
  changed();
  win?.paint();
}

const title = (r: ProjectRun) => (r.workflow ? r.workflow.replace(/-/g, ' ').replace(/^./, (c) => c.toUpperCase()) : r.mode[0].toUpperCase() + r.mode.slice(1));

/** Where the run stands, in a line. */
function standing(r: ProjectRun): string {
  if (r.status === 'done') return r.failed ? 'Ended with the checks failing' : 'Done';
  if (r.status === 'stopped') return 'Stopped';
  if (r.error) return r.error;
  if (r.waiting) return `${r.waiting} waits for you`;
  if (r.mode === 'stages') {
    const states = stageStates(r);
    const at = states.findIndex((s) => s.state === 'now');
    if (at >= 0) return `Stage ${at + 1} of ${states.length} · ${states[at].name}${states[at].asks ? ' · has questions for you' : ''}`;
  }
  return `${r.roles.filter((x) => x.report).length} of ${r.roles.length} handed off`;
}

/** The card for the side, or null when there's no run to show. */
export function runCard(net: Net, openSession: (id: string) => void): HTMLElement | null {
  const r = run;
  if (!r || (r.status !== 'running' && dismissed === r.id)) return null;
  const close = r.status !== 'running'
    ? h('button.hx-run-x', { type: 'button', title: 'Hide', 'aria-label': 'Hide', onclick: (e: Event) => ((e.stopPropagation(), (dismissed = r.id)), (e.target as HTMLElement).closest('.hx-run')?.remove()) }, '✕')
    : '';
  return h('div.hx-run', { class: `${r.status}${r.waiting ? ' waiting' : ''}${r.failed ? ' failed' : ''}` },
    h('button.hx-run-open', { type: 'button', onclick: () => openRun(net, openSession), title: 'Open the run' },
      h('span.hx-run-title', {}, title(r)), h('span.hx-run-now', {}, standing(r))), close);
}

/** The run's window. */
export function openRun(net: Net, openSession: (id: string) => void) {
  win?.modal.close();
  const body = h('div.hx-run-body');
  const el = h('div.modal.hx-run-win', { role: 'dialog', 'aria-label': 'Project run' }, h('header', {}, h('h2', {}, 'Project run')), body);
  const paint = () => {
    const r = run;
    const floor = store.floor;
    if (!r || !floor) return body.replaceChildren(h('p', {}, 'No project is running on this floor.'));
    const stages = r.mode === 'stages';
    const rows = r.roles.map((x, i) => {
      const w = x.worker && store.workers.get(x.worker.id);
      const state = x.report ? (x.verdict ? x.verdict.toUpperCase() : 'Handed off') : x.again ? 'Will go again' : !x.worker ? 'Not started' : w ? STATUS_LABEL[w.status] ?? w.status : 'Left';
      return h('li', {},
        h('div.hx-run-row', {},
          h('span.hx-run-stage', {}, stages ? x.stage || x.role : roleStage(r.roles, i)),
          h('b', {}, x.role),
          h('span.hx-run-state', { class: x.verdict === 'fail' ? 'fail' : '' }, state + (x.round ? ` · round ${x.round + 1}` : '')),
          x.worker && w ? h('button.btn', { type: 'button', onclick: () => (win?.modal.close(), openSession(x.worker!.id)) }, 'Open session') : ''),
        x.report ? h('details', {}, h('summary', {}, 'Handoff'), h('pre', {}, x.report)) : '');
    });
    body.replaceChildren(
      h('p.hx-run-head', {}, h('b', {}, title(r)), ` · ${standing(r)} · started by ${r.by}`),
      h('pre.hx-run-goal', {}, r.goal),
      ...(stages ? [stagesTrack(r), approvalBox(net, floor, r) ?? ''] : []),
      h('ol.hx-run-roles', {}, ...rows),
      stages ? h('details.hx-run-chart', {}, h('summary', {}, 'Flowchart'), flowchart(r.roles, stageStates(r).map((s) => s.state))) : '',
      r.status === 'running'
        ? h('div.hx-set-actions', {},
            r.error ? h('button.btn', { type: 'button', onclick: () => net.send({ t: 'project.retry', floor, id: r.id }) }, 'Retry') : '',
            h('button.btn', { type: 'button', title: 'Nobody else is hired; workers already at work stay', onclick: () => net.send({ t: 'project.stop', floor, id: r.id }) }, 'Stop the run'))
        : '',
    );
  };
  const modal = openModal(el, { onClose: () => (win = null) });
  win = { modal, paint };
  paint();
}
