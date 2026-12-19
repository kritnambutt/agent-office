// The workflow editor's Properties panel: what the selected shape or arrow says (a step's title, who
// does it and its description, a check's FAIL arrow…), or, with nothing selected, the workflow's own
// label, words, how it runs and guidance, and the whole workflow as JSON.

import type { AgentProvider, ProjectMode, Workflow } from '../../../shared/protocol';
import { h } from '../../ui/dom';
import { MAX_TEXT, newId, outOf, type FlowGraph, type FlowNode } from './graph';
import type { Selection } from './canvas';

export interface InspectorHooks {
  graph(): FlowGraph;
  before(): void;
  changed(): void;
  remove(sel: Selection): void;
  /** Loads a whole workflow typed as JSON. */
  load(w: Workflow): void;
  /** The workflow as it would be saved, for the JSON box. */
  current(): Workflow | null;
  readOnly: boolean;
}

const CLIS: AgentProvider[] = ['claude', 'codex', 'gemini', 'opencode', 'antigravity'];
const SHAPES: [ProjectMode, string][] = [
  ['stages', 'Stages: follow the arrows'],
  ['solo', 'Solo: one worker keeps the context'],
  ['team', 'Team: plan, build, review'],
  ['swarm', 'Swarm: builders in parallel'],
];
const DOES: [string, string][] = [
  ['plan', 'Plans: works out what to do'],
  ['build', 'Builds: makes it'],
  ['lead', 'Leads: brings parts together'],
];
const words = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean);

export function inspector(hooks: InspectorHooks) {
  const element = h('div.fe-props');
  const ro = hooks.readOnly;

  /** A text field: the first keystroke after focusing it can be undone in one go. */
  function field(label: string, value: string, set: (v: string) => void, attrs: Record<string, string | number | boolean> = {}, area = 0) {
    let fresh = true;
    const input = h(area ? 'textarea' : 'input', {
      class: 'fe-input',
      ...(area ? { rows: area } : { value }),
      disabled: ro,
      ...attrs,
      onfocus: () => (fresh = true),
      oninput: (e: Event) => {
        if (fresh) hooks.before();
        fresh = false;
        set((e.target as HTMLInputElement).value);
        hooks.changed();
      },
    }) as HTMLInputElement;
    if (area) input.value = value;
    return h('label.fe-field', {}, h('span', {}, label), input);
  }

  function choice(label: string, value: string, options: [string, string][], set: (v: string) => void, title = '') {
    const el = h('select.fe-input', { disabled: ro, onchange: () => (hooks.before(), set(el.value), hooks.changed(), show(current)) },
      ...options.map(([v, text]) => h('option', { value: v }, text))) as HTMLSelectElement;
    el.value = value;
    return h('label.fe-field', { title }, h('span', {}, label), el);
  }

  function tick(label: string, on: boolean, set: (v: boolean) => void, title = '') {
    return h('label.fe-tick', { title }, h('input', { type: 'checkbox', checked: on, disabled: ro, onchange: (e: Event) => (hooks.before(), set((e.target as HTMLInputElement).checked), hooks.changed()) }), label);
  }

  /** The CLIs a role would rather have, in the order they were picked. */
  function prefer(n: FlowNode) {
    const list = n.prefer ?? [];
    return h('div.fe-field', {}, h('span', {}, 'Prefer CLIs (in order)'), h('div.fe-chips', {}, ...CLIS.map((c) => {
      const at = list.indexOf(c);
      return h('button.fe-chip', { type: 'button', class: at >= 0 ? 'on' : '', disabled: ro, onclick: () => {
        hooks.before();
        const next = at >= 0 ? list.filter((x) => x !== c) : [...list, c];
        if (next.length) n.prefer = next;
        else delete n.prefer;
        hooks.changed();
        show(current);
      } }, at >= 0 ? `${at + 1}. ${c}` : c);
    })));
  }

  /** Where a diamond's NO (or FAIL) arrow goes: one of the steps that do the work. */
  function backTo(n: FlowNode) {
    const g = hooks.graph();
    const no = outOf(g, n.id, 'no')[0];
    const steps = g.nodes.filter((m) => m.kind === 'process');
    const word = n.kind === 'check' ? 'FAIL' : 'NO';
    const options: [string, string][] = [['', n.kind === 'check' ? 'The step before (no arrow)' : 'Do that step again (no arrow)'], ...steps.map((m) => [m.id, m.title || m.role] as [string, string])];
    return choice(`${word} goes back to`, no?.to ?? '', options, (v) => {
      g.edges = g.edges.filter((e) => e !== no);
      if (v) g.edges.push({ id: newId('e'), from: n.id, to: v, kind: 'no' });
    }, 'Like a flowchart’s NO arrow: where the run goes back to. Every step from there runs again.');
  }

  function nodePane(n: FlowNode) {
    const del = ro ? '' : h('button.btn.fe-danger', { type: 'button', onclick: () => hooks.remove({ node: n.id }) }, 'Delete shape');
    if (n.kind === 'start' || n.kind === 'end')
      return [h('h4', {}, n.kind === 'start' ? 'Start' : 'Done'), h('p.fe-hint', {}, n.kind === 'start' ? 'Where the run begins. Draw an arrow from here to the first step.' : 'Where the run ends. The last step’s arrow comes here.'), del];
    if (n.kind === 'note')
      return [h('h4', {}, 'Text'), h('p.fe-hint', {}, 'A heading or a note on the diagram. The run doesn’t read it.'),
        field('Heading', n.title, (v) => (n.title = v), { maxlength: 80 }),
        field('Text', n.text, (v) => (n.text = v), { maxlength: MAX_TEXT.note }, 5), del];
    if (n.kind === 'approve')
      return [h('h4', {}, 'You approve?'), h('p.fe-hint', {}, 'After the step before it hands off, the run waits for you: Approve and go on (YES), or Send back with notes (NO).'), backTo(n), del];
    const check = n.kind === 'check';
    return [
      h('h4', {}, check ? 'Check' : 'Process step'),
      h('p.fe-hint', {}, check
        ? 'A worker checks the step of work before it and says PASS or FAIL. A FAIL sends the work back.'
        : 'One worker does this step. Steps side by side that point to the same next step work at the same time.'),
      field('Title', n.title, (v) => (n.title = v), { maxlength: MAX_TEXT.title, placeholder: check ? 'Code review' : 'Spec', 'data-focus': 'title' }),
      field(check ? 'Who checks' : 'Who does it', n.role, (v) => (n.role = v), { maxlength: MAX_TEXT.role, placeholder: check ? 'Reviewer' : 'Spec writer' }),
      field(check ? 'What it checks' : 'Description', n.text, (v) => (n.text = v), { maxlength: MAX_TEXT.text, placeholder: check ? 'What PASS means, and where it reads the work' : 'What this step does and which files it leaves for the next one' }, 4),
      check ? '' : choice('Does', n.does ?? 'build', DOES, (v) => (n.does = v as FlowNode['does'])),
      prefer(n),
      check ? '' : tick('Talks with me first', !!n.ask, (v) => (v ? (n.ask = true) : delete n.ask), 'It interviews you in its session (one question at a time) before it hands off: a “grill me”.'),
      check ? backTo(n) : '',
      del,
    ];
  }

  function edgePane(id: string) {
    const g = hooks.graph();
    const e = g.edges.find((x) => x.id === id);
    if (!e) return [];
    const from = g.nodes.find((n) => n.id === e.from);
    const to = g.nodes.find((n) => n.id === e.to);
    const name = (n?: FlowNode) => (!n ? '?' : n.kind === 'start' ? 'Start' : n.kind === 'end' ? 'Done' : n.kind === 'approve' ? 'You approve?' : n.title || n.role);
    const diamond = from?.kind === 'check' || from?.kind === 'approve';
    const [yes, no] = from?.kind === 'check' ? ['PASS: go on', 'FAIL: go back'] : ['YES: go on', 'NO: go back'];
    return [
      h('h4', {}, 'Arrow'),
      h('p.fe-hint', {}, `From ${name(from)} to ${name(to)}.`),
      diamond ? choice('This arrow is', e.kind, [['next', yes], ['no', no]], (v) => (e.kind = v as typeof e.kind)) : '',
      ro ? '' : h('button.btn.fe-danger', { type: 'button', onclick: () => hooks.remove({ edge: e.id }) }, 'Delete arrow'),
    ];
  }

  function workflowPane() {
    const m = hooks.graph().meta;
    const json = h('textarea.fe-input.fe-json', { rows: 12, spellcheck: 'false', disabled: ro, 'aria-label': 'Workflow as JSON' }) as HTMLTextAreaElement;
    const jsonNote = h('p.fe-problem', { hidden: true });
    const details = h('details.fe-json-box', { ontoggle: () => {
      if (!details.open) return;
      const w = hooks.current();
      json.value = w ? JSON.stringify(w, null, 2) : '';
      jsonNote.hidden = !!w;
      jsonNote.textContent = w ? '' : 'Fix the problems on the diagram first.';
    } }, h('summary', {}, 'Edit as JSON'), json, jsonNote,
    ro ? '' : h('button.btn', { type: 'button', onclick: () => {
      try {
        hooks.load(JSON.parse(json.value) as Workflow);
      } catch (err) {
        jsonNote.hidden = false;
        jsonNote.textContent = `That isn’t JSON: ${(err as Error).message}`;
      }
    } }, 'Use this JSON'));
    return [
      h('h4', {}, 'Workflow'),
      field('Label', m.label, (v) => (m.label = v), { maxlength: 60 }),
      field('Name', m.name, (v) => (m.name = v), { maxlength: 40, pattern: '[a-z0-9-]+', title: 'Lower-case letters, digits and dashes' }),
      field('What it’s for', m.about, (v) => (m.about = v), { maxlength: 300 }, 2),
      field('Keywords (words in a goal that pick it)', m.keywords.join(', '), (v) => (m.keywords = words(v)), { placeholder: 'web, website, เว็บ' }),
      choice('How it runs', m.shape, SHAPES, (v) => (m.shape = v as ProjectMode)),
      field('Rounds (times a check can send work back)', String(m.rounds ?? 2), (v) => (m.rounds = Math.min(5, Math.max(1, Number(v) || 2))), { type: 'number', min: 1, max: 5 }),
      field('Guidance (every worker in it reads this)', m.guidance ?? '', (v) => (m.guidance = v || undefined), { maxlength: 2000 }, 4),
      details,
    ];
  }

  let current: Selection = null;
  function show(sel: Selection) {
    current = sel;
    const g = hooks.graph();
    const node = sel?.node ? g.nodes.find((n) => n.id === sel.node) : undefined;
    element.replaceChildren(...(node ? nodePane(node) : sel?.edge ? edgePane(sel.edge) : workflowPane()));
  }

  return {
    element,
    show,
    /** Puts the cursor in the selected step's title. */
    focusTitle() {
      (element.querySelector('[data-focus="title"]') as HTMLInputElement | null)?.select();
    },
  };
}
