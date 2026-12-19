// The composer's chips for where and how a new session starts, as Claude Code's desktop app has them:
// the project it works in (pick another, add one, or none: the office's scratch folder), whether it works on the project's current
// branch or in a new worktree of its own, and whether it's one session or a team running a workflow.

import './session-chips.css';
import type { Net } from '../net';
import type { ProjectInfo } from '../../shared/protocol';
import { cloneLabel } from '../../shared/floors';
import { store } from '../state';
import { h } from '../ui/dom';
import { worktreePref } from '../ui/prompt';
import { addProject } from './add-project';
import { teamFlows } from './team';
import { caret, chipMenu, icon, menuItem, type ChipMenu } from './chip-menu';

const FOLDER = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2 4.5c0-.6.4-1 1-1h3.2l1.3 1.5H13c.6 0 1 .4 1 1V12c0 .6-.4 1-1 1H3c-.6 0-1-.4-1-1z"/></svg>';
const BRANCH = '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="4.5" cy="3.5" r="1.5"/><circle cx="4.5" cy="12.5" r="1.5"/><circle cx="11.5" cy="5.5" r="1.5"/><path d="M4.5 5v6M11.5 7c0 2.5-3 2.5-7 4"/></svg>';
const NONE = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4.5 4.5l7 7M11.5 4.5l-7 7"/></svg>';
const PLUS = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 3v10M3 8h10"/></svg>';
const PEOPLE = '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="6" cy="5.5" r="2"/><path d="M2.5 13c0-2 1.6-3.5 3.5-3.5S9.5 11 9.5 13"/><circle cx="11" cy="6" r="1.6"/><path d="M10.5 9.6c1.7 0 3 1.4 3 3.2"/></svg>';
const PERSON = '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="5.5" r="2.2"/><path d="M4 13.5c0-2.3 1.8-4 4-4s4 1.7 4 4"/></svg>';

const glyph = (svg: string) => icon('sc-icon', svg);

/** /Users/ada/x as ~/x, for a line under a menu item. */
const tildeHome = (dir: string) => dir.replace(/^(\/Users|\/home)\/[^/]+(?=\/)/, '~');

/** Whether the floor you're on is the scratch floor: a session there works in no project. */
export const noProject = () => !!store.currentFloor()?.scratch;

/**
 * The project a new session works in: the floor you're on. Picking another goes there; "No project"
 * goes to the office's scratch folder (making it the first time), as Claude Code's desktop app has
 * "Don't work in a project".
 */
export function projectChip(net: Net): ChipMenu {
  return chipMenu({
    title: 'The project the session works in',
    align: 'left',
    face: () => [glyph(noProject() ? NONE : FOLDER), h('span.mp-name', {}, noProject() ? 'No project' : (store.currentFloor()?.name ?? 'No project')), caret()],
    build(menu, close) {
      const search = h('input.mp-input.sc-search', { type: 'search', placeholder: 'Search projects', autocomplete: 'off', spellcheck: 'false', 'aria-label': 'Search projects' }) as HTMLInputElement;
      const list = h('div.mp-list');
      for (const f of store.floors) {
        if (f.scratch) continue;
        const here = f.id === store.floor;
        const b = menuItem(f.name, here, () => {
          close();
          if (!here) net.send({ t: 'floor.go', floor: f.id });
        }, { note: f.cloning ? cloneLabel(f.clone) : (f.repo ?? f.dir), disabled: !!f.cloning, lead: glyph(FOLDER) });
        b.dataset.find = `${f.name} ${f.repo ?? ''} ${f.dir}`.toLowerCase();
        list.append(b);
      }
      search.addEventListener('input', () => {
        const q = search.value.trim().toLowerCase();
        for (const b of list.querySelectorAll<HTMLElement>('.mp-item')) b.hidden = !!q && !b.dataset.find!.includes(q);
      });
      search.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter') return;
        e.preventDefault();
        list.querySelector<HTMLElement>('.mp-item:not([hidden]):not(:disabled)')?.click();
      });
      menu.append(h('div.mp-typed', {}, search), list, h('div.mp-line'));
      menu.append(menuItem('New project', false, () => {
        close();
        addProject(net);
      }, { lead: glyph(PLUS), note: store.me.admin ? 'Add a folder on the office’s machine' : 'Only an admin can add projects' }));
      const scratch = store.floors.find((f) => f.scratch);
      menu.append(menuItem('No project', noProject(), () => {
        close();
        if (!noProject()) net.send({ t: 'floor.scratch' });
      }, { lead: glyph(NONE), note: `Work in a scratch folder${scratch ? ` (${tildeHome(scratch.dir)})` : ''}, outside every project` }));
    },
  });
}

const WT_KEY = 'agent-office.worktree';

export interface BranchChip extends ChipMenu {
  /** Whether the session gets a new worktree of its own. */
  worktree(): boolean;
}

/**
 * Where in the project a session works: on the branch its checkout is on now, with every other
 * session there, or in a new worktree, a folder and branch of its own cut from that branch, so
 * sessions side by side never step on each other. Nothing to pick in a folder that isn't git.
 */
export function branchChip(project: ProjectInfo): BranchChip | null {
  const branch = project.branch;
  if (!branch) return null;
  const name = branch === 'HEAD' ? 'detached HEAD' : branch;
  let own = worktreePref();
  const set = (on: boolean) => {
    own = on;
    try {
      localStorage.setItem(WT_KEY, on ? '1' : '0');
    } catch {
      // storage blocked
    }
    chip.paint();
  };
  const chip = chipMenu({
    title: 'Work on the current branch, or in a new worktree of its own',
    align: 'left',
    face: () => [glyph(BRANCH), h('span.mp-name', {}, own ? 'New worktree' : name), own ? h('span.mp-dim', {}, `from ${name}`) : null, caret()].filter((n): n is HTMLElement => !!n),
    build(menu, close) {
      menu.append(h('div.mp-head', {}, 'Where it works'));
      const pick = (on: boolean) => () => {
        set(on);
        close();
      };
      menu.append(menuItem(h('span', {}, 'Current branch ', h('span.mp-dim', {}, name)), !own, pick(false), { note: 'Right in the project’s checkout, with any other session there. Fine for one at a time.' }));
      menu.append(menuItem('New worktree', own, pick(true), { note: `A new branch in a folder of its own, cut from ${name}, so sessions side by side never collide. Its pull request comes from there.` }));
    },
  });
  return { ...chip, worktree: () => own };
}

let team = false;

export interface ModeChip extends ChipMenu {
  team(): boolean;
}

/** One session at a free desk, or a team: the office runs a workflow for the task (Settings › Workflows). */
export function modeChip(net: Net, changed: () => void): ModeChip {
  const flowName = () => teamFlows.list(net).find((w) => w.name === teamFlows.chosen())?.label ?? 'the office picks';
  const chip = chipMenu({
    title: 'One session, or a team that runs a workflow',
    align: 'left',
    face: () => [glyph(team ? PEOPLE : PERSON), h('span.mp-name', {}, team ? 'Team' : 'One session'), team ? h('span.mp-dim', {}, flowName()) : null, caret()].filter((n): n is HTMLElement => !!n),
    build(menu, close) {
      const set = (on: boolean) => () => {
        const was = team;
        team = on;
        if (!on) close();
        chip.paint();
        if (was !== on) changed();
      };
      menu.append(h('div.mp-head', {}, 'Start'));
      menu.append(menuItem('One session', !team, set(false), { lead: glyph(PERSON), note: 'One agent at a free desk; its terminal opens here.' }));
      menu.append(menuItem('Team', team, set(true), { lead: glyph(PEOPLE), note: 'The office runs a workflow: stages one after another, a team or a swarm, with checks that can send the work back.' }));
      if (!team) return;
      menu.append(h('div.mp-line'), h('div.mp-head', {}, 'Workflow'));
      const list = h('div.mp-list.sc-flows');
      const pickFlow = (name: string) => () => {
        teamFlows.choose(name);
        close();
        chip.paint();
      };
      list.append(menuItem('The office picks', !teamFlows.chosen(), pickFlow(''), { note: 'From what the task says' }));
      for (const w of teamFlows.list(net)) list.append(menuItem(w.label, teamFlows.chosen() === w.name, pickFlow(w.name), { note: w.about }));
      menu.append(list);
    },
  });
  // The workflows come in after the chip is drawn.
  teamFlows.watch(() => (chip.element.isConnected ? chip.paint() : false));
  return { ...chip, team: () => team };
}
