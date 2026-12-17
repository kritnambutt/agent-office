// Settings › Workflows' editor: one workflow as a form (its name, words, shape and roles in order),
// with stage, "asks me" and "I approve" for a stages workflow, and the same workflow as JSON for
// anyone who'd rather type it (docs/workflows.md). It edits a copy; Save sends it to the office.

import { stagesOf } from '../../shared/project';
import { flowchart } from '../ui/flowchart';
import type { AgentProvider, ProjectMode, RoleKind, Workflow, WorkflowRole } from '../../shared/protocol';
import { h } from '../ui/dom';
import './workflows.css';

const SHAPES: [ProjectMode, string][] = [
  ['stages', 'Stages: one after another'],
  ['solo', 'Solo: one worker keeps the context'],
  ['team', 'Team: plan, build, review'],
  ['swarm', 'Swarm: builders in parallel'],
];
const KINDS: [RoleKind, string, string][] = [
  ['plan', 'Plan', 'Works out what to do: requirements, a spec, a plan, a story'],
  ['build', 'Build', 'Makes it'],
  ['lead', 'Lead', 'Brings the parts together'],
  ['verify', 'Check', 'Checks the work before it and says PASS or FAIL; FAIL sends it back'],
];

export interface WorkflowForm {
  element: HTMLElement;
  /** The workflow as the form has it now, or why it can't be read. */
  value(): Workflow | string;
  /** Shows w in the form. */
  load(w: Workflow): void;
}

const words = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean);

/** The editor. readOnly: the person isn't an admin, so it only shows. */
export function workflowForm(readOnly: boolean): WorkflowForm {
  let draft: Workflow = { name: '', label: '', about: '', keywords: [], shape: 'stages', roles: [] };
  const element = h('div.hx-wf');
  const jsonText = h('textarea.hx-set-text', { spellcheck: 'false', rows: 14, 'aria-label': 'Workflow as JSON', disabled: readOnly }) as HTMLTextAreaElement;
  const jsonNote = h('p.hx-set-problems', { hidden: true });
  const json = h('details.hx-wf-json', { ontoggle: () => json.open && (jsonText.value = JSON.stringify(draft, null, 2)) },
    h('summary', {}, 'Edit as JSON'), jsonText, jsonNote,
    readOnly ? '' : h('div.hx-set-actions', {}, h('button.btn', { type: 'button', onclick: () => {
      try {
        load(JSON.parse(jsonText.value) as Workflow);
        jsonNote.hidden = true;
      } catch (e) {
        jsonNote.hidden = false;
        jsonNote.textContent = `That isn't JSON: ${(e as Error).message}`;
      }
    } }, 'Use this JSON')));

  /** A text field bound to one of the draft's fields. */
  function field(label: string, value: string, set: (v: string) => void, attrs: Record<string, unknown> = {}, area = false) {
    const input = h(area ? 'textarea' : 'input', { class: 'hx-set-input', value, disabled: readOnly, ...attrs, oninput: (e: Event) => set((e.target as HTMLInputElement).value) });
    if (area) (input as HTMLTextAreaElement).value = value;
    return h('label.hx-wf-field', {}, h('span', {}, label), input);
  }

  function select<T extends string>(label: string, value: T, options: [T, string, string?][], set: (v: T) => void) {
    const el = h('select.hx-set-input', { disabled: readOnly, 'aria-label': label, onchange: () => set(el.value as T) },
      ...options.map(([v, text, title]) => h('option', { value: v, title: title ?? '' }, text))) as HTMLSelectElement;
    el.value = value;
    return el;
  }

  /** The stages as a flowchart, as the run will go through them. */
  function track() {
    if (draft.shape !== 'stages' || !draft.roles.length) return '';
    return h('div.hx-wf-chart', {}, flowchart(draft.roles));
  }

  /** Where a NO from role i goes: the usual place, or an earlier stage of work. */
  function backSelect(r: WorkflowRole, i: number) {
    const stages = stagesOf(draft.roles);
    const here = stages.findIndex((s) => s.roles.includes(i));
    const options: [string, string][] = [['', r.kind === 'verify' ? 'The stage before' : 'This stage again']];
    for (const s of stages.slice(0, here + (r.kind === 'verify' ? 0 : 1))) if (!s.check) options.push([s.name, s.name]);
    const el = h('select.hx-set-input', { disabled: readOnly, 'aria-label': 'NO goes back to', onchange: () => {
      if (el.value) r.back = el.value;
      else delete r.back;
      refreshTrack();
    } }, ...options.map(([v, text]) => h('option', { value: v }, text))) as HTMLSelectElement;
    el.value = r.back ?? '';
    if (el.selectedIndex < 0) el.value = '';
    return h('label.hx-wf-field', { title: 'Like a flowchart’s NO arrow: where the run goes when this check fails or you send it back. Every stage from there runs again.' },
      h('span', {}, r.kind === 'verify' ? 'FAIL goes back to' : 'NO goes back to'), el);
  }

  function roleRow(r: WorkflowRole, i: number) {
    const staged = draft.shape === 'stages';
    const move = (by: number) => {
      const j = i + by;
      if (j < 0 || j >= draft.roles.length) return;
      [draft.roles[i], draft.roles[j]] = [draft.roles[j], draft.roles[i]];
      paint();
    };
    const tick = (label: string, title: string, key: 'ask' | 'approve') =>
      h('label.hx-wf-tick', { title }, h('input', { type: 'checkbox', checked: !!r[key], disabled: readOnly, onchange: (e: Event) => {
        if ((e.target as HTMLInputElement).checked) r[key] = true;
        else delete r[key];
        paint();
      } }), label);
    return h('li.hx-wf-role', {},
      h('div.hx-wf-line', {},
        h('span.hx-wf-n', {}, String(i + 1)),
        staged ? field('Stage', r.stage ?? '', (v) => ((r.stage = v || undefined), refreshTrack()), { maxlength: 40, placeholder: r.role || 'Same as the role', onchange: () => paint() }) : '',
        field('Role', r.role, (v) => ((r.role = v), refreshTrack()), { maxlength: 40 }),
        h('label.hx-wf-field.hx-wf-kind', {}, h('span', {}, 'Does'), select('Kind', r.kind, KINDS, (v) => ((r.kind = v), paint()))),
        readOnly ? '' : h('span.hx-wf-tools', {},
          h('button.btn.hx-wf-icon', { type: 'button', title: 'Move up', 'aria-label': 'Move up', disabled: i === 0, onclick: () => move(-1) }, '↑'),
          h('button.btn.hx-wf-icon', { type: 'button', title: 'Move down', 'aria-label': 'Move down', disabled: i === draft.roles.length - 1, onclick: () => move(1) }, '↓'),
          h('button.btn.hx-wf-icon', { type: 'button', title: 'Remove', 'aria-label': 'Remove role', onclick: () => (draft.roles.splice(i, 1), paint()) }, '✕'))),
      field('Focus', r.focus, (v) => (r.focus = v), { maxlength: 240, placeholder: 'What this role does, in a line or two' }),
      h('div.hx-wf-line', {},
        field('Prefer CLIs', (r.prefer ?? []).join(', '), (v) => {
          const list = words(v) as AgentProvider[];
          if (list.length) r.prefer = list;
          else delete r.prefer;
        }, { placeholder: 'claude, codex' }),
        staged ? tick('Asks me', 'It talks with you in its session (asks, waits for your answers) before it hands off: a "grill me" interview', 'ask') : '',
        staged ? tick('I approve', 'Once its stage hands off, the run waits for you to approve it or send it back with notes', 'approve') : '',
        staged && (r.kind === 'verify' || r.approve) ? backSelect(r, i) : ''));
  }

  let trackSlot: HTMLElement = h('div');
  function refreshTrack() {
    const next = h('div', {}, track());
    trackSlot.replaceWith(next);
    trackSlot = next;
  }

  function paint() {
    trackSlot = h('div', {}, track());
    const add = readOnly ? '' : h('button.btn', { type: 'button', onclick: () => {
      const last = draft.roles.at(-1);
      const kind: RoleKind = last?.kind === 'verify' || !last ? 'build' : 'verify';
      draft.roles.push({ role: kind === 'verify' ? 'Checker' : 'Role ' + (draft.roles.length + 1), focus: '', kind, ...(draft.shape === 'stages' ? { stage: '' } : {}) });
      paint();
    } }, '+ Add role');
    const shape = select('Shape', draft.shape, SHAPES, (v) => ((draft.shape = v), paint()));
    const rounds = h('input.hx-set-input', { type: 'number', min: 1, max: 5, value: String(draft.rounds ?? 2), disabled: readOnly, 'aria-label': 'Rounds',
      oninput: () => (draft.rounds = Number(rounds.value) || undefined) }) as HTMLInputElement;
    element.replaceChildren(
      h('div.hx-wf-line', {},
        field('Label', draft.label, (v) => (draft.label = v), { maxlength: 60 }),
        field('Name', draft.name, (v) => (draft.name = v), { maxlength: 40, pattern: '[a-z0-9-]+', title: 'Lower-case letters, digits and dashes' })),
      field('About', draft.about, (v) => (draft.about = v), { maxlength: 300 }),
      field('Keywords (words in a goal that pick it, any language)', draft.keywords.join(', '), (v) => (draft.keywords = words(v)), { placeholder: 'web, website, เว็บ' }),
      h('div.hx-wf-line', {},
        h('label.hx-wf-field', {}, h('span', {}, 'How it runs'), shape),
        h('label.hx-wf-field.hx-wf-rounds', { title: 'How many times a check can send the work back' }, h('span', {}, 'Rounds'), rounds)),
      draft.shape === 'stages'
        ? h('p.hx-set-note', {}, 'Stages run one after another, in this order. Roles next to each other with the same stage work at the same time. A Check stage looks at the stage of work before it and sends it back on FAIL. Each stage starts from the one before and reads what it handed off.')
        : '',
      trackSlot,
      h('ol.hx-wf-roles', {}, ...draft.roles.map(roleRow)),
      add,
      field('Guidance (every worker in it reads this)', draft.guidance ?? '', (v) => (draft.guidance = v || undefined), { maxlength: 2000, rows: 3 }, true),
      json,
    );
    if (json.open) jsonText.value = JSON.stringify(draft, null, 2);
  }

  function load(w: Workflow) {
    const { source: _source, ...rest } = w;
    draft = structuredClone({ ...rest, keywords: rest.keywords ?? [], roles: rest.roles ?? [] });
    paint();
  }

  function value(): Workflow | string {
    if (!draft.roles.length) return 'Give the workflow at least one role.';
    const roles = draft.roles.map((r) => {
      const out: WorkflowRole = { role: r.role.trim(), focus: r.focus.trim(), kind: r.kind };
      if (r.prefer?.length) out.prefer = r.prefer;
      if (draft.shape === 'stages') {
        if (r.stage?.trim()) out.stage = r.stage.trim();
        if (r.ask) out.ask = true;
        if (r.approve) out.approve = true;
        if (r.back && (r.approve || r.kind === 'verify')) out.back = r.back;
      }
      return out;
    });
    return { ...draft, name: draft.name.trim(), label: draft.label.trim(), about: draft.about.trim(), roles };
  }

  paint();
  return { element, value, load };
}
