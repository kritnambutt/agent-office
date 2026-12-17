// The harness's composer: what you see with no session open. Say what to work on, pick the CLI (the
// office's default worker unless you change it), and a new session starts at a free desk on this
// floor, its terminal opening as soon as it's there.

import type { Net } from '../net';
import { store } from '../state';
import { DESK_BY_ID, nextFreeSeat } from '../../shared/layout';
import { $, h, toast } from '../ui/dom';
import { providerPicker } from '../ui/provider';
import { repoPicker, worktreePref } from '../ui/prompt';
import { dictateParts } from '../ui/dictate';
import { repoChoices } from '../shared/hiring';
import { startTeam, workflowPicker } from './team';

export interface Composer {
  /** Builds it again for the floor you're on now. */
  render(): void;
  /** Puts text in the box and focuses it. With `issue`, the session takes that GitHub issue. */
  fill(text: string, issue?: number): void;
  focus(): void;
}

/** `started` gets the desk the new session is going to, so its terminal can open once it's there. */
export function composer(net: Net, started: (deskId: string) => void): Composer {
  const box = $('hx-compose');
  let ta: HTMLTextAreaElement | null = null;
  let issue: number | undefined;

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
    const picker = providerPicker(p, 'hx-provider', 'CLI', true);
    const wtBox = h('input', { type: 'checkbox', id: 'hx-wt' }) as HTMLInputElement;
    wtBox.checked = worktreePref();
    const wtRow = p.branch ? h('label.hx-c-wt', { for: 'hx-wt', title: 'A branch of its own, so sessions running side by side never collide' }, wtBox, 'Own worktree') : null;
    const teamBox = h('input', { type: 'checkbox', id: 'hx-team' }) as HTMLInputElement;
    const teamRow = h('label.hx-c-wt', { for: 'hx-team', title: 'The office runs a workflow for the task: stages one after another, one worker who keeps the whole context, a team, or a swarm, with checks that can send the work back' }, teamBox, 'Team');
    const flow = workflowPicker(net);
    flow.hidden = true;
    teamBox.addEventListener('change', () => (flow.hidden = !teamBox.checked));
    const repos = repoPicker(p.branch ? repoChoices() : undefined, wtBox);
    const also = repos.element?.querySelector('span');
    if (also) also.textContent = 'Also work in';
    const free = nextFreeSeat((id) => !!store.workerAtDesk(id), store.floorPlan.wing);
    // The 🎤 goes left of Send, and what it hears shows under the box.
    const dictate = dictateParts(ta);
    const go = h('button.hx-c-go', { type: 'submit', disabled: !free, title: 'Start session (⌘/Ctrl + Enter)', 'aria-label': 'Start session' });
    go.innerHTML = '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 16V4M5 9l5-5 5 5"/></svg>';
    const form = h(
      'form.hx-c',
      {},
      h('h1.hx-c-title', {}, 'What should we work on?'),
      h('p.hx-c-where', {}, free ? `In ${floor.name}, at ${DESK_BY_ID.get(free.id)?.label ?? 'a free desk'}` : `Every desk in ${floor.name} is taken. End a session first.`),
      h('div.hx-c-box', {}, dictate.field, h('div.hx-c-bar', {}, picker.element, teamRow, flow, wtRow, dictate.controls, go)),
      h('div.hx-c-under', {}, h('span', {}, '⌘/Ctrl + Enter to start'), repos.element),
    );
    const submit = () => {
      const prompt = ta!.value.trim();
      if (!prompt) return ta!.focus();
      if (teamBox.checked && store.floor) {
        startTeam(net, store.floor, prompt, (said) => toast(said));
        ta!.value = '';
        return toast('Picking a team for this task…');
      }
      if (!picker.valid()) return;
      const desk = nextFreeSeat((id) => !!store.workerAtDesk(id), store.floorPlan.wing)?.id;
      if (!desk) return toast('Every desk is taken. End a session first', 'warn');
      try {
        localStorage.setItem('agent-office.worktree', wtBox.checked ? '1' : '0');
      } catch {
        // storage blocked
      }
      const picked = repos.value();
      net.send({
        t: 'worker.spawn',
        deskId: desk,
        prompt,
        worktree: !!wtRow && wtBox.checked,
        provider: picker.value(),
        model: picker.model(),
        effort: picker.effort(),
        repos: picked.length ? picked : undefined,
        issue,
      });
      ta!.value = '';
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
