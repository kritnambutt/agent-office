// The harness's composer: what you see with no session open. Say what to work on; under the box pick
// the project and whether it works on the current branch or in a new worktree (left), and the agent,
// model and effort (right, Settings' default worker unless you pick another). A new session starts at
// a free desk on that project's floor, its terminal opening as soon as it's there. The chip in the box
// starts a team on a workflow instead. Files attached with the + (or dragged or pasted in) go with
// the prompt as paths the agent opens (attachments.ts).

import type { Net } from '../net';
import { store } from '../state';
import { DESK_BY_ID, nextFreeSeat } from '../../shared/layout';
import { $, h, toast } from '../ui/dom';
import { dictateParts } from '../ui/dictate';
import { startTeam } from './team';
import { agentMenus } from './model-picker';
import { branchChip, modeChip, noProject, projectChip } from './session-chips';
import { attachments } from './attachments';

export interface Composer {
  /** Builds it again for the floor you're on now. */
  render(): void;
  /** Puts text in the box and focuses it. With `issue`, the session takes that GitHub issue. */
  fill(text: string, issue?: number): void;
  focus(): void;
}

/** The line under the title: where the next session goes, or that there's no desk for it. */
function where(project: string, desk: string | null | undefined) {
  const place = noProject() ? 'With no project, in a scratch folder' : `In ${project}`;
  if (!desk) return `Every desk ${noProject() ? 'for sessions with no project' : `in ${project}`} is taken. End a session first.`;
  return `${place}, at ${desk}`;
}

/** `started` gets the desk the new session is going to, so its terminal can open once it's there. */
export function composer(net: Net, started: (deskId: string) => void): Composer {
  const box = $('hx-compose');
  let ta: HTMLTextAreaElement | null = null;
  let issue: number | undefined;
  // Kept across renders, like what's typed: picking another project doesn't take the files off.
  const files = attachments();
  files.bind(box, () => ta);

  const render = () => {
    const p = store.project;
    const floor = store.currentFloor();
    if (!p || !floor) {
      ta = null;
      box.replaceChildren(h('div.hx-c', {}, h('h1.hx-c-title', {}, 'Pick a project'), h('p.hx-c-where', {}, 'Choose a project on the left to start a session in it.')));
      return;
    }
    const draft = ta?.value ?? '';
    ta = h('textarea.hx-c-text', { rows: 3, placeholder: 'Describe a task, like fixing the flaky login test and opening a PR', 'aria-label': 'What to work on' }) as HTMLTextAreaElement;
    ta.value = draft;
    const picker = agentMenus(p);
    const project = projectChip(net);
    const branch = branchChip(p);
    // A team runs a workflow with its own roles and worktrees: the branch and agent picks are a session's.
    const mode = modeChip(net, () => {
      if (branch) branch.element.hidden = mode.team();
      picker.element.hidden = mode.team();
    });
    if (branch) branch.element.hidden = mode.team();
    picker.element.hidden = mode.team();
    const free = nextFreeSeat((id) => !!store.workerAtDesk(id), store.floorPlan.wing);
    // The 🎤 goes left of Send, and what it hears shows under the box.
    const dictate = dictateParts(ta);
    const go = h('button.hx-c-go', { type: 'submit', disabled: !free, title: 'Start session (⌘/Ctrl + Enter)', 'aria-label': 'Start session' });
    go.innerHTML = '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 16V4M5 9l5-5 5 5"/></svg>';
    const form = h(
      'form.hx-c',
      {},
      h('h1.hx-c-title', {}, 'What should we work on?'),
      h('p.hx-c-where', {}, where(floor.name, free && (DESK_BY_ID.get(free.id)?.label ?? 'a free desk'))),
      h('div.hx-c-box', {}, files.tray, dictate.field, h('div.hx-c-bar', {}, files.button, mode.element, dictate.controls, go)),
      h('div.hx-c-under', {}, h('div.hx-c-where-row', {}, project.element, branch?.element ?? null), picker.element),
    );
    const submit = () => {
      if (!ta!.value.trim() && !files.any()) return ta!.focus();
      const waiting = files.blocked();
      if (waiting) return toast(waiting, 'warn');
      const prompt = files.prompt(ta!.value);
      if (mode.team() && store.floor) {
        startTeam(net, store.floor, prompt, (said) => toast(said));
        ta!.value = '';
        files.clear();
        return toast('Picking a team for this task…');
      }
      if (!picker.valid()) return;
      const desk = nextFreeSeat((id) => !!store.workerAtDesk(id), store.floorPlan.wing)?.id;
      if (!desk) return toast('Every desk is taken. End a session first', 'warn');
      net.send({
        t: 'worker.spawn',
        deskId: desk,
        prompt,
        worktree: !!branch?.worktree(),
        provider: picker.value(),
        model: picker.model(),
        effort: picker.effort(),
        issue,
      });
      ta!.value = '';
      files.clear();
      issue = undefined;
      started(desk);
    };
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      submit();
    });
    ta.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        submit();
      }
    });
    box.replaceChildren(form);
  };

  return {
    render,
    fill(text, to) {
      if (!ta) return;
      issue = to;
      ta.value = text;
      ta.focus();
    },
    focus: () => ta?.focus(),
  };
}
