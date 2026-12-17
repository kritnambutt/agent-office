// The composer's "Team" path: the office reads the goal, picks a workflow (one worker who keeps the whole
// context, a team, or a swarm with a checker), and starts it as a project on this floor. Nothing is
// asked between the two: the pick and the installed CLIs come back, and project.start goes out.

import type { Net } from '../net';
import { store } from '../state';
import { rolesFrom } from '../../shared/project';
import type { AgentProvider, ServerMsg, Workflow, WorkflowPick } from '../../shared/protocol';
import { h, toast } from '../ui/dom';
import { officeChoice } from '../ui/provider';

interface Pending {
  floor: string;
  goal: string;
  pick?: WorkflowPick;
  installed?: AgentProvider[];
  done: (said: string) => void;
}
let pending: Pending | null = null;

/** The floor's workflows, for the composer's picker, and the one picked ('' lets the office choose). */
let flows: { floor: string; list: Workflow[] } | null = null;
let chosen = '';
let pickers: HTMLSelectElement[] = [];

function fill(select: HTMLSelectElement) {
  const list = flows?.floor === store.floor ? flows.list : [];
  select.replaceChildren(h('option', { value: '' }, 'Workflow: the office picks'),
    ...list.map((w) => h('option', { value: w.name, title: w.about }, w.label)));
  select.value = list.some((w) => w.name === chosen) ? chosen : '';
}

/** A picker of the floor's workflows, shown beside Team in the composer. */
export function workflowPicker(net: Net): HTMLSelectElement {
  const select = h('select.hx-c-flow', { 'aria-label': 'Workflow', title: 'Which workflow the team follows (Settings › Workflows)', onchange: () => (chosen = select.value) }) as HTMLSelectElement;
  pickers = [...pickers.filter((p) => p.isConnected), select];
  fill(select);
  if (store.floor && flows?.floor !== store.floor) net.send({ t: 'workflow.list', floor: store.floor });
  return select;
}

/** Asks for a team for goal, with the workflow picked (or the one the goal's words point to);
 * done gets one line on what was picked once the project is starting. */
export function startTeam(net: Net, floor: string, goal: string, done: (said: string) => void) {
  pending = { floor, goal, done };
  net.send({ t: 'project.inspect', floor });
  net.send({ t: 'workflow.suggest', floor, goal, ...(chosen ? { workflow: chosen } : {}) });
}

/** The harness feeds every server message through here. */
export function routeTeamMessage(net: Net, msg: ServerMsg) {
  if (msg.t === 'workflow.list' && msg.floor === store.floor) {
    flows = { floor: msg.floor, list: msg.workflows };
    pickers.filter((p) => p.isConnected).forEach(fill);
  }
  const p = pending;
  if (!p) return;
  if (msg.t === 'workflow.suggest' && msg.floor === p.floor && msg.goal === p.goal) p.pick = msg.pick;
  else if (msg.t === 'project.info' && msg.floor === p.floor) {
    if (msg.run?.status === 'running') return fail('A project is already running on this floor. Stop it first.');
    p.installed = msg.installed;
  } else if ((msg.t === 'workflow.error' || msg.t === 'project.error') && msg.floor === p.floor) return fail(msg.error);
  if (!p.pick || !p.installed) return;
  pending = null;
  const project = store.project;
  if (!p.installed.length || !project) return toast('No agent CLI is installed on the office machine', 'warn');
  const roles = rolesFrom(p.pick.roles, p.installed, officeChoice(project));
  net.send({ t: 'project.start', floor: p.floor, request: { mode: p.pick.mode, goal: p.goal, roles, workflow: p.pick.workflow, rounds: p.pick.rounds } });
  p.done(`${p.pick.mode === 'solo' ? 'One worker' : p.pick.mode === 'stages' ? 'Stage by stage' : `A ${p.pick.mode} of ${roles.length}`} · ${p.pick.why}`);
}

function fail(error: string) {
  pending = null;
  toast(error, 'warn');
}
