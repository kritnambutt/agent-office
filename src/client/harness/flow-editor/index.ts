// The workflow editor (docs/workflows.md): a workflow as a diagram you draw, like a diagram app. Shapes
// down the left (a process step, a check, "You approve?", Start, Done and text), the diagram in the
// middle, and on the right the selected shape's properties or a chat that changes the diagram for you.
// Settings › Workflows opens it; Save sends the workflow to the office as the run will follow it.

import type { Net } from '../../net';
import type { ServerMsg, Workflow, WorkflowScope } from '../../../shared/protocol';
import { h, openModal } from '../../ui/dom';
import { flowCanvas, type Selection } from './canvas';
import { chatPanel, history } from './chat';
import { fromWorkflow, toWorkflow, type FlowGraph, type FlowNode, type NodeKind } from './graph';
import { inspector } from './inspector';
import './editor.css';

export interface FlowEditor {
  /** Server messages for the floor: the list after a save, the AI's design, errors. */
  receive(msg: ServerMsg): void;
}

const SHAPES: { kind: NodeKind; label: string; hint: string }[] = [
  { kind: 'process', label: 'Process', hint: 'A step one worker does: a title, who does it and a description' },
  { kind: 'check', label: 'Check', hint: 'A worker checks the step before it: PASS goes on, FAIL goes back' },
  { kind: 'approve', label: 'You approve?', hint: 'The run waits for you: YES goes on, NO goes back' },
  { kind: 'start', label: 'Start', hint: 'Where the run begins' },
  { kind: 'end', label: 'Done', hint: 'Where the run ends' },
  { kind: 'note', label: 'Text', hint: 'A heading or a note; the run doesn’t read it' },
];

/** Unsaved drawings, by floor and workflow, so closing the editor by mistake loses nothing. */
const drafts = new Map<string, FlowGraph>();

/** A drawing in words, for the AI when it can't be read as a workflow yet. */
function describe(g: FlowGraph): string {
  const name = (n?: FlowNode) => (!n ? '?' : n.kind === 'start' ? 'Start' : n.kind === 'end' ? 'Done' : n.kind === 'approve' ? 'You approve?' : `${n.title || n.role}`);
  const byId = new Map(g.nodes.map((n) => [n.id, n]));
  const steps = g.nodes
    .filter((n) => n.kind === 'process' || n.kind === 'check')
    .map((n) => `- ${n.kind === 'check' ? 'Check' : 'Step'} "${n.title}" by ${n.role || '?'}${n.kind === 'process' ? ` (${n.does ?? 'build'}${n.ask ? ', asks the person' : ''})` : ''}: ${n.text}`);
  const arrows = g.edges.map((e) => `- ${name(byId.get(e.from))} → ${name(byId.get(e.to))}${e.kind === 'no' ? ' (NO/FAIL)' : ''}`);
  return [...steps, 'Arrows:', ...arrows].join('\n');
}

const SVG_ICONS: Record<NodeKind, string> = {
  process: '<rect x="3" y="7" width="26" height="18" rx="3"/>',
  check: '<path d="M16 4 L29 16 L16 28 L3 16 Z"/>',
  approve: '<path d="M16 4 L29 16 L16 28 L3 16 Z"/><path d="M11 16.5l3.5 3.5 6.5-7" class="tick"/>',
  start: '<rect x="3" y="10" width="26" height="12" rx="6"/>',
  end: '<rect x="3" y="10" width="26" height="12" rx="6"/><rect x="7" y="13" width="18" height="6" rx="3" class="in"/>',
  note: '<path d="M7 8h18M7 14h18M7 20h12"/>',
};

export function openFlowEditor(net: Net, opts: { floor: string; workflow: Workflow; admin: boolean; onClose?: () => void }): FlowEditor {
  const { floor, admin } = opts;
  const key = `${floor}/${opts.workflow.name}`;
  const restored = drafts.get(key);
  let g: FlowGraph = restored ? structuredClone(restored) : fromWorkflow(opts.workflow);
  let dirty = !!restored;
  let saving: string | null = null;
  let askedFresh = false;
  const undo: string[] = [];
  const redo: string[] = [];
  const readOnly = !admin;

  const title = h('b.fe-name');
  const status = h('span.fe-status');
  const undoBtn = h('button.btn.fe-icon', { type: 'button', title: 'Undo (⌘Z)', 'aria-label': 'Undo', onclick: () => step(undo, redo) }, '↶');
  const redoBtn = h('button.btn.fe-icon', { type: 'button', title: 'Redo (⇧⌘Z)', 'aria-label': 'Redo', onclick: () => step(redo, undo) }, '↷');
  const zoomText = h('span.fe-zoom', {}, '100%');

  const before = () => {
    undo.push(JSON.stringify(g));
    if (undo.length > 100) undo.shift();
    redo.length = 0;
  };
  function step(from: string[], to: string[]) {
    const last = from.pop();
    if (!last) return;
    to.push(JSON.stringify(g));
    g = JSON.parse(last) as FlowGraph;
    changed();
    canvas.setSelection(null);
  }

  // ---- Problems: what keeps the drawing from running --------------------------------------------
  const problemList = h('ul.fe-problem-list');
  const problemHead = h('button.fe-problem-head', { type: 'button', onclick: () => problems.classList.toggle('open') });
  const problems = h('div.fe-problems', {}, problemHead, problemList);
  function check() {
    const { problems: list } = toWorkflow(g);
    const errors = list.filter((p) => p.error);
    canvas.mark(errors.flatMap((p) => (p.node ? [p.node] : [])));
    problems.hidden = !list.length;
    problems.classList.toggle('bad', errors.length > 0);
    problemHead.textContent = errors.length
      ? `${errors.length} problem${errors.length === 1 ? '' : 's'} to fix before saving`
      : `${list.length} note${list.length === 1 ? '' : 's'} on how it will run`;
    problemList.replaceChildren(...list.map((p) => h('li', { class: p.error ? 'error' : '', onclick: () => p.node && canvas.setSelection({ node: p.node }) }, p.text)));
    return list;
  }

  function header() {
    title.textContent = g.meta.label || 'Untitled workflow';
    status.textContent = saving ? 'Saving…' : dirty ? 'Not saved' : opts.workflow.source === 'built-in' ? 'Built in' : 'Saved';
    status.classList.toggle('dirty', dirty);
    undoBtn.toggleAttribute('disabled', !undo.length || readOnly);
    redoBtn.toggleAttribute('disabled', !redo.length || readOnly);
    zoomText.textContent = `${Math.round(canvas.zoom() * 100)}%`;
  }

  function changed() {
    dirty = true;
    drafts.set(key, structuredClone(g));
    canvas.render();
    check();
    header();
    props.show(canvas.selected());
  }

  function remove(sel: Selection) {
    if (!sel || readOnly) return;
    before();
    if (sel.node) {
      g.nodes = g.nodes.filter((n) => n.id !== sel.node);
      g.edges = g.edges.filter((e) => e.from !== sel.node && e.to !== sel.node);
    } else if (sel.edge) g.edges = g.edges.filter((e) => e.id !== sel.edge);
    canvas.setSelection(null);
    changed();
  }

  /** Puts a workflow on the diagram in place of the one there, as a step that can be undone. */
  function load(w: Workflow, keepName = true) {
    before();
    const name = g.meta.name;
    g = fromWorkflow(w);
    if (keepName && name) g.meta.name = name;
    canvas.setSelection(null);
    changed();
    requestAnimationFrame(() => (canvas.fit(), header()));
  }

  const canvas = flowCanvas(() => g, {
    before,
    changed,
    select: (sel) => props.show(sel),
    edit: () => (tab('props'), props.focusTitle()),
  }, readOnly);
  const props = inspector({
    graph: () => g,
    before,
    changed,
    remove,
    load: (w) => load(w, false),
    current: () => toWorkflow(g).workflow ?? null,
    readOnly,
  });
  const chat = chatPanel({
    readOnly,
    send(ask, fresh) {
      const { workflow, problems: list } = toWorkflow(g);
      const past = history(chat.lines().slice(0, -1));
      let text = past ? `Earlier in this chat:\n${past}\nNow: ${ask}` : ask;
      if (!workflow && !fresh)
        text += `\n\nThe diagram as drawn can't run yet (${list.filter((p) => p.error).map((p) => p.text).join(' ')}). Fix that too. It has:\n${describe(g)}\nKeep the name "${g.meta.name}", the label "${g.meta.label}" and shape "${g.meta.shape}".`;
      askedFresh = fresh;
      net.send({ t: 'workflow.design', floor, ask: text.slice(0, 4000), ...(workflow && !fresh ? { workflow } : {}) });
    },
  });

  // ---- The shapes down the left ------------------------------------------------------------------
  const palette = h('aside.fe-palette', { 'aria-label': 'Shapes' }, h('h4', {}, 'Shapes'),
    h('div.fe-shapes', {}, ...SHAPES.map((s) => {
      const item = h('button.fe-shape-btn', { type: 'button', title: s.hint, draggable: 'true', disabled: readOnly, onclick: () => canvas.add(s.kind) });
      item.innerHTML = `<svg viewBox="0 0 32 32" aria-hidden="true">${SVG_ICONS[s.kind]}</svg>`;
      item.append(h('span', {}, s.label));
      item.addEventListener('dragstart', (e) => e.dataTransfer?.setData('text/x-flow-shape', s.kind));
      return item;
    })),
    h('p.fe-hint', {}, 'Click a shape to add it after the selected one, or drag it onto the diagram.'),
    h('p.fe-hint', {}, 'Hover a shape and drag one of its dots onto another to connect them. Click a dot to add the next step that way.'),
    h('p.fe-hint', {}, 'Drag the background to move around, ⌘ + scroll or pinch to zoom, Delete removes what’s selected.'));

  // ---- Properties and Ask AI on the right --------------------------------------------------------
  const propsTab = h('button.fe-tab', { type: 'button', onclick: () => tab('props') }, 'Properties');
  const chatTab = h('button.fe-tab', { type: 'button', onclick: () => tab('chat') }, 'Ask AI');
  const side = h('aside.fe-side', {}, h('div.fe-tabs', { role: 'tablist' }, propsTab, chatTab), props.element, chat.element);
  function tab(which: 'props' | 'chat') {
    propsTab.classList.toggle('on', which === 'props');
    chatTab.classList.toggle('on', which === 'chat');
    props.element.hidden = which !== 'props';
    chat.element.hidden = which !== 'chat';
    if (which === 'chat') chat.focus();
  }

  const note = h('p.fe-banner', { hidden: true });
  const save = (scope: WorkflowScope) => {
    const { workflow, problems: list } = toWorkflow(g);
    if (!workflow) {
      problems.classList.add('open');
      const first = list.find((p) => p.error && p.node);
      if (first?.node) canvas.setSelection({ node: first.node });
      return;
    }
    saving = workflow.name;
    note.hidden = true;
    header();
    net.send({ t: 'workflow.save', floor, scope, workflow });
  };
  const tidy = () => {
    const { workflow } = toWorkflow(g);
    if (!workflow) return problems.classList.add('open');
    const notes = g.nodes.filter((n) => n.kind === 'note');
    before();
    const name = g.meta.name;
    g = fromWorkflow({ ...workflow, layout: [], notes: [] });
    g.meta.name = name;
    g.nodes.push(...notes);
    changed();
    requestAnimationFrame(() => (canvas.fit(), header()));
  };

  const el = h('div.modal.fe-editor', { role: 'dialog', 'aria-label': 'Workflow editor' },
    h('header.fe-top', {},
      h('div.fe-title', {}, title, status),
      h('div.fe-tools', {}, undoBtn, redoBtn, h('span.fe-sep'),
        h('button.btn.fe-icon', { type: 'button', title: 'Zoom out', 'aria-label': 'Zoom out', onclick: () => (canvas.zoomBy(1 / 1.2), header()) }, '−'),
        zoomText,
        h('button.btn.fe-icon', { type: 'button', title: 'Zoom in', 'aria-label': 'Zoom in', onclick: () => (canvas.zoomBy(1.2), header()) }, '+'),
        h('button.btn', { type: 'button', title: 'Fit the whole diagram in view', onclick: () => (canvas.fit(), header()) }, 'Fit'),
        readOnly ? '' : h('button.btn', { type: 'button', title: 'Lay the diagram out again, top to bottom', onclick: tidy }, 'Tidy up')),
      readOnly
        ? h('span.fe-ro', {}, 'Only admins can change workflows')
        : h('div.fe-saves', {},
            h('button.btn', { type: 'button', title: 'Every project on this computer can use it', onclick: () => save('machine') }, 'Save for this computer'),
            h('button.btn.primary', { type: 'button', title: 'Only this project uses it', onclick: () => save('floor') }, 'Save for this project'))),
    note,
    h('div.fe-main', {}, palette, h('div.fe-center', {}, canvas.element, problems), side));

  el.addEventListener('keydown', (e) => {
    const t = e.target as HTMLElement;
    if (t.closest('input, textarea, select, [contenteditable]') || readOnly) return;
    const mod = e.metaKey || e.ctrlKey;
    if (e.key === 'Delete' || e.key === 'Backspace') {
      e.preventDefault();
      remove(canvas.selected());
    } else if (mod && e.key.toLowerCase() === 'z') {
      e.preventDefault();
      if (e.shiftKey) step(redo, undo);
      else step(undo, redo);
    } else if (mod && e.key.toLowerCase() === 'y') {
      e.preventDefault();
      step(redo, undo);
    }
  });
  el.addEventListener('wheel', () => requestAnimationFrame(header), { passive: true });

  if (restored) {
    note.hidden = false;
    note.replaceChildren('Your unsaved changes to this workflow are back. ',
      h('button.fe-link', { type: 'button', onclick: () => {
        drafts.delete(key);
        g = fromWorkflow(opts.workflow);
        dirty = false;
        note.hidden = true;
        canvas.setSelection(null);
        canvas.render();
        check();
        header();
        requestAnimationFrame(() => canvas.fit());
      } }, 'Throw them away'));
  }

  openModal(el, { doing: 'drawing a workflow', onClose: () => opts.onClose?.() });
  tab('props');
  canvas.render();
  check();
  props.show(null);
  header();
  requestAnimationFrame(() => (canvas.fit(), header()));

  return {
    receive(msg) {
      if (!('floor' in msg) || msg.floor !== floor) return;
      if (msg.t === 'workflow.list' && saving) {
        if (!msg.workflows.some((w) => w.name === saving)) return;
        opts.workflow = msg.workflows.find((w) => w.name === saving)!;
        saving = null;
        dirty = false;
        drafts.delete(key);
        drafts.delete(`${floor}/${opts.workflow.name}`);
        header();
      } else if (msg.t === 'workflow.design') {
        load(msg.workflow, !askedFresh);
        chat.reply(msg.why);
      } else if (msg.t === 'workflow.error') {
        if (chat.fail(msg.error)) return;
        saving = null;
        note.hidden = false;
        note.textContent = msg.error;
        header();
      }
    },
  };
}
