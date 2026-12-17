import { SEATS, deskBuilt } from '../../../shared/layout';
import { GOAL_LIMIT, MAX_BUDGET, MIN_BUDGET, PLAN_JSON_LIMIT, PLAN_LIMIT, REPORT_LIMIT, budgetNote, forkLines, laneNote, projectCommand, roleStage, rolesFrom, stagesOf } from '../../../shared/project';
import type { ProjectInfo, ProjectMode, ProjectRun, Workflow, WorkflowPick } from '../../../shared/protocol';
import type { Ctx } from '../../core/context';
import { store } from '../../state';
import { dictateField } from '../../ui/dictate';
import { h, openModal, STATUS_LABEL } from '../../ui/dom';
import { choiceLabel, officeChoice, PROVIDER_LABEL } from '../../ui/provider';
import { approvalBox, stagesTrack } from '../../ui/stages';
import { projectRoster } from './roster';
import './ui.css';

const modes = [
  ['solo', 'Solo', 'One worker'],
  ['team', 'Team', 'Plan → Build → Review'],
  ['swarm', 'Swarm', 'Parallel builders'],
] as const;

export function openProject(ctx: Ctx, floor: string, project: ProjectInfo, terminal: (id: string) => void) {
  const { net, messages } = ctx;
  const body = h('div.body', {}, 'Checking installed agents…');
  const foot = h('footer');
  const status = h('div.grow', { role: 'status' });
  const el = h('div.modal.project-command', { role: 'dialog', 'aria-label': 'Project command' },
    h('header', {}, h('span.pc-icon', {}, '>_'), h('h2', {}, 'Project command'), h('span.pc-floor', {}, project.name)), body, foot);
  const subscriptions: (() => void)[] = [];
  const modal = openModal(el, { doing: 'project command', onClose: () => subscriptions.forEach((off) => off()) });
  const goal = h('textarea', {
    id: 'pc-goal', rows: 3, maxlength: GOAL_LIMIT, 'aria-label': 'Project goal',
    placeholder: 'Describe the goal or try /swarm Build a booking app with a calendar and an API',
  });
  const prompt = dictateField(goal);
  const submit = h('button.btn.pc-launch', { type: 'button', onclick: launch });
  let mode: ProjectMode = 'team';
  let roster: ReturnType<typeof projectRoster> | undefined;
  let newCommand = false;
  let pending = false;
  let run: ProjectRun | undefined;
  /** The workflow the roster came from, while it's the one on screen. */
  let picked: { workflow: string; rounds: number } | undefined;
  let workflows: Workflow[] = [];
  const buttons = modes.map(([key, name, note]) => h('button.pc-mode', { type: 'button', onclick: () => {
    goal.value = projectCommand(goal.value, mode).goal;
    select(key);
  } }, h('strong', {}, name), h('small', {}, note)));
  const why = h('p.pc-why', { hidden: true });
  // A cap on what the run's workers spend; it stops once they have.
  const budget = h('input', { id: 'pc-budget', type: 'number', min: MIN_BUDGET, max: MAX_BUDGET, step: 0.5, placeholder: 'No cap', inputmode: 'decimal' }) as HTMLInputElement;
  const budgetRow = h('div.pc-budget', {}, h('label', { for: 'pc-budget' }, 'Budget $'), budget,
    h('small', {}, 'The run stops once its workers have spent this much.'));
  const chooser = h('select.pc-workflow', { 'aria-label': 'Workflow', onchange: () => {
    const w = workflows.find((x) => x.name === chooser.value);
    if (w) apply({ workflow: w.name, mode: w.shape, roles: w.roles, rounds: w.rounds ?? 2, why: w.about });
  } }) as HTMLSelectElement;
  const ask = (draft: boolean) => {
    const text = projectCommand(goal.value, mode).goal;
    if (!text) return goal.focus();
    why.hidden = false;
    why.textContent = draft ? 'Drafting a team for this goal…' : 'Picking a team for this goal…';
    net.send({ t: 'workflow.suggest', floor, goal: text, draft });
  };
  const auto = h('div.pc-auto', {},
    h('button.pc-link', { type: 'button', onclick: () => ask(false), title: 'Picks a workflow, and one worker or a swarm, from what the goal says' }, '✨ Pick a team for this goal'),
    h('button.pc-link', { type: 'button', onclick: () => ask(true), title: 'A small model reads the goal and writes the roles' }, 'Draft one with AI'),
    chooser);

  function select(next: ProjectMode) {
    mode = next;
    picked = undefined;
    why.hidden = true;
    chooser.value = '';
    buttons.forEach((btn, i) => btn.setAttribute('aria-pressed', String(modes[i][0] === mode)));
    roster?.show(mode);
  }

  /** Puts the office's pick (or a chosen workflow) in the roster. */
  function apply(pick: WorkflowPick) {
    if (!roster || run) return;
    mode = pick.mode;
    buttons.forEach((btn, i) => btn.setAttribute('aria-pressed', String(modes[i][0] === mode)));
    roster.load(mode, rolesFrom(pick.roles, roleInstalled, officeChoice(project)));
    picked = { workflow: pick.workflow, rounds: pick.rounds };
    chooser.value = workflows.some((w) => w.name === pick.workflow) ? pick.workflow : '';
    why.hidden = false;
    why.textContent = (pick.drafted ? 'Drafted for this goal. ' : '') + pick.why;
  }
  let roleInstalled: ProjectInfo['agentProviders'] = [];

  function update() {
    if (!roster) return;
    const team = roster.roles();
    const count = team.length;
    // A stages run has one stage at work at a time.
    const need = mode === 'stages' ? Math.max(0, ...stagesOf(team).map((s) => s.roles.length)) : count;
    const free = SEATS.filter((d) => deskBuilt(d, store.floorPlan.wing) && !store.workerAtDesk(d.id)).length;
    const { limit, workers } = store.machine;
    const room = Math.max(0, Math.min(free, limit === undefined ? Infinity : limit - workers));
    const enough = need <= room;
    submit.disabled = pending || !count || !enough || !projectCommand(goal.value, mode).goal;
    submit.textContent = pending ? 'Starting…' : mode === 'solo' ? 'Start worker' : mode === 'stages' ? `Start ${stagesOf(team).length} stages` : 'Start ' + mode + ' · ' + count;
    status.classList.toggle('pc-error', !enough);
    status.textContent = !enough ? 'Only ' + room + ' spaces free. Choose a smaller team or free up desks.' :
      (project.branch ? 'Separate Git worktrees' : 'Shared folder · no Git isolation') + ' · Ctrl/⌘ + Enter';
  }

  function updateCapacity() {
    if (run || !roster || pending) return;
    const value = [store.machine.workers, store.machine.limit, store.workers.size, store.floorPlan.wing].join('/');
    if (capacity !== value) update();
    capacity = value;
  }
  let capacity = '';

  function launch() {
    if (pending || !roster || submit.disabled || !roster.valid()) return;
    if (!budget.checkValidity()) return void budget.reportValidity();
    const cap = budget.value === '' ? undefined : Number(budget.value);
    const request = { ...projectCommand(goal.value, mode), roles: roster.roles(), ...(picked ? picked : {}), ...(cap === undefined ? {} : { budget: cap }) };
    pending = true;
    update();
    net.send({ t: 'project.start', floor, request });
  }

  goal.addEventListener('input', () => {
    const command = projectCommand(goal.value, mode);
    if (command.mode !== mode) select(command.mode);
    else update();
  });
  goal.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.isComposing) {
      e.preventDefault();
      launch();
    }
  });

  function refresh() {
    net.send({ t: 'project.inspect', floor });
  }

  function setup(installed: ProjectInfo['agentProviders']) {
    run = undefined;
    pending = false;
    if (!installed.length) {
      body.replaceChildren('No agent CLI found. Install and sign in to an agent on the office machine, then refresh.');
      foot.replaceChildren(h('button.btn', { onclick: refresh }, 'Refresh'));
      return;
    }
    roleInstalled = installed;
    roster = projectRoster(floor, project, installed, update, () => {
      picked = undefined;
      why.hidden = true;
      chooser.value = '';
    });
    net.send({ t: 'workflow.list', floor });
    const found = installed.map((p) => PROVIDER_LABEL[p]).join(' · ');
    body.replaceChildren(
      h('div.pc-line', {}, h('label', { for: 'pc-goal' }, 'What should we build?'), h('small', {}, 'Type or dictate a goal')),
      prompt,
      h('div.pc-modes', {}, ...buttons),
      auto,
      why,
      roster.element,
      budgetRow,
      h('div.pc-installed', { title: 'Installed on the office machine. Sign-in may still be required.' },
        h('b', {}, 'Installed  '), found, roster.copilotNote));
    foot.replaceChildren(status, submit);
    select(mode);
    goal.focus();
  }

  // Update only the status labels while someone is reading a report or typing a manual handoff.
  let statuses: (() => void)[] = [];
  function progress(current: ProjectRun) {
    if (pending) {
      roster?.save();
      goal.value = '';
    }
    pending = false;
    newCommand = false;
    run = current;
    const active = current.status === 'running';
    const { id, roles } = current;
    statuses = [];
    const list = h('div.pc-list');
    for (const [i, r] of roles.entries()) {
      const stage = roleStage(roles, i);
      const worker = r.worker;
      const state = h('span.pc-status');
      const desk = h('button.pc-link', { type: 'button', onclick: () => {
        if (!worker) return;
        modal.close();
        terminal(worker.id);
      } }, worker?.name + ' ↗');
      const staged = current.mode === 'stages';
      const row = h('div.pc-step', {}, h('div.pc-line', {}, h('span.pc-stage', { 'data-stage': stage, 'data-named': staged ? '' : undefined }, staged ? r.stage || r.role : stage),
        h('span.pc-what', {}, h('strong', {}, r.role), h('small', {}, choiceLabel(r))), worker && desk, state));
      statuses.push(() => {
        const w = worker && store.workers.get(worker.id);
        desk.disabled = !w;
        const lane = laneNote(r);
        const again = (r.round ? ` · round ${r.round + 1}` : '') + (lane && active ? ` · ${lane}` : '');
        state.textContent = (r.report ? (r.verdict ? r.verdict.toUpperCase() : 'Handed off') : !active ? 'Stopped' : !worker ? 'Waiting' : w ? STATUS_LABEL[w.status] : 'Left') + again;
        state.classList.toggle('reported', !!r.report && r.verdict !== 'fail');
        state.classList.toggle('failed', !!r.report && r.verdict === 'fail');
        state.classList.toggle('stuck', !r.report && active && (r.lane === 'quiet' || r.lane === 'stalled'));
      });
      if (r.report) {
        row.append(h('details', { open: i === roles.length - 1 }, h('summary', {}, stage === 'Plan' ? 'Read plan' : stage === 'Verify' ? 'Read verdict' : 'Read report'), h('pre', {}, r.report)));
      } else if (active && worker) {
        const input = h('textarea', { rows: 3, 'aria-label': 'Manual handoff', placeholder: 'Paste the plan or work report here.', maxlength: stage === 'Plan' ? (current.mode === 'swarm' ? PLAN_JSON_LIMIT : PLAN_LIMIT) : REPORT_LIMIT });
        const pass = h('button.btn', { type: 'button', onclick: () => {
          if (input.value.trim()) net.send({ t: 'project.report', floor, id, worker: worker.id, report: input.value.trim() });
        } }, 'Submit handoff');
        row.append(h('details', { 'data-worker': worker.id },
          h('summary', {}, 'Hand off manually'), h('p', {}, 'Use this only if the worker finished without running office-project. This can start the next workers.'), input, pass));
      }
      list.append(row);
    }
    statuses.forEach((paint) => paint());
    // Another builder may finish while a teammate is writing a handoff.
    for (const old of body.querySelectorAll<HTMLDetailsElement>('details[data-worker]')) {
      const replacement = [...list.querySelectorAll<HTMLDetailsElement>('details[data-worker]')].find((d) => d.dataset.worker === old.dataset.worker);
      if (replacement && old.open) replacement.replaceWith(old);
    }
    const flow = current.workflow ? ' · ' + (workflows.find((w) => w.name === current.workflow)?.label ?? current.workflow) : '';
    body.replaceChildren(h('div.pc-line', {}, h('strong', {}, current.mode.toUpperCase() + flow + ' · ' + current.by),
      h('small', {}, [roles.filter((r) => r.report).length + ' / ' + roles.length + ' reports', budgetNote(current)].filter(Boolean).join(' · '))),
      h('pre.pc-goal', {}, current.goal), ...(current.plan ? [planSign(current.plan)] : []),
      ...(current.mode === 'stages' ? [stagesTrack(current), approvalBox(net, floor, current) ?? ''] : []), list,
      ...(current.forks?.length ? [h('div.pc-forks', {}, h('strong', {}, '🧩 Helpers'), h('ul', {}, ...forkLines(current).map((l) => h('li', {}, l))))] : []));
    status.classList.toggle('pc-error', !!current.error);
    status.textContent = current.error || (active ? (current.waiting ? `${current.waiting} waits for you: approve it or send it back.` : 'Workers hand off with office-project. You can close this window.') :
      current.status === 'done' ? (current.failed ? 'The checks still fail after the last round. Read the verdict before you use it.' : 'All reports received.') : 'Handoffs stopped. Existing workers stay at their desks.');
    const stop = h('button.btn', { type: 'button', title: 'Stop future hires. Workers already hired stay at their desks.',
      onclick: () => net.send({ t: 'project.stop', floor, id }) }, 'Stop handoffs');
    const another = h('button.btn.pc-launch', { type: 'button', onclick: () => {
      newCommand = true;
      run = undefined;
      statuses = [];
      refresh();
    } }, 'New command');
    foot.replaceChildren(status, active ? stop : another);
    if (active && current.error) foot.append(h('button.btn', { onclick: () => net.send({ t: 'project.retry', floor, id }) }, 'Retry'));
  }

  subscriptions.push(
    messages.on('project.info', (m) => {
      if (m.floor !== floor) return;
      if (m.run && (!newCommand || m.run.status === 'running')) progress(m.run);
      else setup(m.installed);
    }),
    messages.on('project.run', (m) => { if (m.floor === floor) progress(m.run); }),
    messages.on('project.error', (m) => {
      if (m.floor !== floor) return;
      pending = false;
      if (!run) update();
      status.textContent = m.error;
      status.classList.add('pc-error');
    }),
    messages.on('workflow.list', (m) => {
      if (m.floor !== floor) return;
      workflows = m.workflows;
      const value = chooser.value;
      chooser.replaceChildren(h('option', { value: '' }, 'Or choose a workflow…'), ...workflows.map((w) => h('option', { value: w.name, title: w.about }, w.label)));
      chooser.value = value;
    }),
    messages.on('workflow.suggest', (m) => { if (m.floor === floor) apply(m.pick); }),
    messages.on('workflow.error', (m) => {
      if (m.floor !== floor) return;
      why.hidden = false;
      why.textContent = m.error;
    }),
    store.on('workers', () => {
      statuses.forEach((paint) => paint());
      if (!run && roster && !pending) updateCapacity();
    }),
    store.on('floorPlan', updateCapacity),
    store.on('machine', updateCapacity),
    store.on('floor', () => { if (store.floor !== floor) modal.close(); else refresh(); }),
  );
  refresh();
}

/** A swarm's plan as a sign above its roles: what done looks like, and who builds which files. */
function planSign(plan: NonNullable<ProjectRun['plan']>) {
  return h('div.pc-plan', {}, h('strong', {}, '📋 Plan'), h('p', {}, plan.summary),
    h('ul', {}, ...plan.criteria.map((c) => h('li', {}, '✓ ' + c))),
    h('ul', {}, ...plan.assignments.map((a) => h('li', {}, h('b', {}, a.role), ' · ' + a.task + (a.files.length ? ` (${a.files.length} file${a.files.length === 1 ? '' : 's'})` : '')))));
}
