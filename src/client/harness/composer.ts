// The harness's composer: what you see with no session open. Say what to work on, pick the CLI (the
// office's default worker unless you change it), and a new session starts at a free desk on this
// floor, its terminal opening as soon as it's there.

import type { Net } from '../net';
import { store } from '../state';
import { DESK_BY_ID, nextFreeSeat } from '../../shared/layout';
import { $, h, toast } from '../ui/dom';
import { providerPicker } from '../ui/provider';
import { repoPicker, worktreePref } from '../ui/prompt';
import { dictateField } from '../ui/dictate';
import { repoChoices } from '../shared/hiring';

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
      box.replaceChildren(h('div.hx-c-card', {}, h('h1.hx-c-title', {}, 'Pick a project'), h('p.hx-c-note', {}, 'Choose a project on the left to start a session in it.')));
      return;
    }
    const draft = ta?.value ?? '';
    ta = h('textarea.hx-c-text', { rows: 6, placeholder: 'Fix the flaky login test, then open a PR', 'aria-label': 'What to work on' }) as HTMLTextAreaElement;
    ta.value = draft;
    const picker = providerPicker(p, 'hx-provider', 'CLI');
    const wtBox = h('input', { type: 'checkbox', id: 'hx-wt' }) as HTMLInputElement;
    wtBox.checked = worktreePref();
    const wtRow = p.branch ? h('label.hx-c-wt', { for: 'hx-wt', title: 'A branch of its own, so sessions running side by side never collide' }, wtBox, '🌿 In its own worktree and branch') : null;
    const repos = repoPicker(p.branch ? repoChoices() : undefined, wtBox);
    const free = nextFreeSeat((id) => !!store.workerAtDesk(id), store.floorPlan.wing);
    const go = h('button.btn.primary.hx-c-go', { type: 'submit', disabled: !free }, 'Start session');
    const form = h(
      'form.hx-c-card',
      {},
      h('h1.hx-c-title', {}, `What should we do in ${floor.name}?`),
      h('p.hx-c-note', {}, free ? `It starts at ${DESK_BY_ID.get(free.id)?.label ?? 'a free desk'}, and you can watch and type into its terminal.` : 'Every desk is taken. End a session first.'),
      dictateField(ta),
      h('div.hx-c-row', {}, picker.element),
      wtRow || repos.element ? h('div.hx-c-row', {}, wtRow, repos.element) : null,
      h('div.hx-c-foot', {}, h('small.hx-c-hint', {}, '⌘/Ctrl + Enter starts it'), go),
    );
    const submit = () => {
      const prompt = ta!.value.trim();
      if (!prompt) return ta!.focus();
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
