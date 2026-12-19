// The workflow editor's canvas: the diagram (graph.ts) drawn in SVG on a grid, like a diagram app.
// Drag a shape to move it; drag one of the four dots on its sides onto another shape to connect them,
// into empty space to add a step there, or click a dot to add the next step that way. Drag the
// background to pan, ⌘/Ctrl + wheel (or a pinch) to zoom. Read-only, it only draws and pans.

import { freshNode, newId, outOf, sizeOf, type FlowEdge, type FlowGraph, type FlowNode, type NodeKind } from './graph';

export type Selection = { node?: string; edge?: string } | null;

export interface CanvasHooks {
  /** Before the canvas changes the graph, so it can be undone. */
  before(): void;
  /** After it has. */
  changed(): void;
  select(sel: Selection): void;
  /** A double-click on a shape: open what it says. */
  edit(node: string): void;
}

export interface FlowCanvas {
  element: HTMLElement;
  render(): void;
  selected(): Selection;
  setSelection(sel: Selection): void;
  zoomBy(f: number): void;
  fit(): void;
  zoom(): number;
  /** Adds a shape of kind at a point on screen, or in the middle of the view; connected from the selected shape when there is one. */
  add(kind: NodeKind, clientX?: number, clientY?: number): FlowNode;
  /** Problem marks: shapes to outline in red. */
  mark(ids: string[]): void;
}

const NS = 'http://www.w3.org/2000/svg';
const GRID = 20;

function svg<K extends keyof SVGElementTagNameMap>(tag: K, attrs: Record<string, string | number> = {}, text?: string) {
  const e = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  if (text !== undefined) e.textContent = text;
  return e;
}

let measure: CanvasRenderingContext2D | null = null;
/** text broken into lines that fit width at size px, at most max of them (the last ends in … when cut). */
function wrap(text: string, width: number, size: number, max: number): string[] {
  measure ??= document.createElement('canvas').getContext('2d');
  const w = (s: string) => (measure ? ((measure.font = `${size}px system-ui, -apple-system, sans-serif`), measure.measureText(s).width) : s.length * size * 0.55);
  const lines: string[] = [];
  for (const para of text.split('\n')) {
    let line = '';
    for (const word of para.split(/\s+/).filter(Boolean)) {
      const next = line ? line + ' ' + word : word;
      if (w(next) <= width || !line) line = next;
      else (lines.push(line), (line = word));
    }
    lines.push(line);
  }
  if (lines.length > max) {
    const cut = lines.slice(0, max);
    let last = cut[max - 1];
    while (last && w(last + '…') > width) last = last.slice(0, -1);
    cut[max - 1] = last + '…';
    return cut;
  }
  return lines;
}

const snap = (v: number) => Math.round(v / (GRID / 2)) * (GRID / 2);
type Side = 'top' | 'right' | 'bottom' | 'left';
const SIDES: Side[] = ['top', 'right', 'bottom', 'left'];

function anchor(n: FlowNode, side: Side) {
  const { w, h } = sizeOf(n);
  if (side === 'top') return { x: n.x + w / 2, y: n.y };
  if (side === 'bottom') return { x: n.x + w / 2, y: n.y + h };
  if (side === 'left') return { x: n.x, y: n.y + h / 2 };
  return { x: n.x + w, y: n.y + h / 2 };
}

/** The path an arrow takes: down and across with right angles, and a NO going back up out to the right. */
function route(a: FlowNode, b: FlowNode, kind: FlowEdge['kind'], lane: number, all: FlowNode[]): { d: string; lx: number; ly: number } {
  const A = sizeOf(a);
  const B = sizeOf(b);
  if (b.y > a.y + A.h + 8) {
    const s = anchor(a, 'bottom');
    const t = anchor(b, 'top');
    if (Math.abs(s.x - t.x) <= 6) return { d: `M${s.x} ${s.y} V${t.y - 2}`, lx: s.x + 6, ly: s.y + 14 };
    const mid = s.y + Math.max(14, (t.y - s.y) / 2);
    return { d: `M${s.x} ${s.y} V${mid} H${t.x} V${t.y - 2}`, lx: s.x + 6, ly: s.y + 14 };
  }
  if (b.y + B.h < a.y - 8 || kind === 'no') {
    // Back up: out of the right side, along a lane of its own, into the target's right side.
    const s = anchor(a, 'right');
    const t = anchor(b, 'right');
    // Clear of every shape between the two, so it doesn't cut through a step beside the way.
    const top = Math.min(s.y, t.y);
    const low = Math.max(s.y, t.y);
    const beside = all.filter((n) => n.kind !== 'note' && n.y < low && n.y + sizeOf(n).h > top).map((n) => n.x + sizeOf(n).w);
    const x = Math.max(s.x, t.x, ...beside) + 28 + lane * 14;
    return { d: `M${s.x} ${s.y} H${x} V${t.y} H${t.x + 2}`, lx: s.x + 6, ly: s.y - 6 };
  }
  const right = b.x > a.x;
  const s = anchor(a, right ? 'right' : 'left');
  const t = anchor(b, right ? 'left' : 'right');
  const mid = (s.x + t.x) / 2;
  return { d: `M${s.x} ${s.y} H${mid} V${t.y} H${t.x + (right ? -2 : 2)}`, lx: s.x + (right ? 6 : -30), ly: s.y - 6 };
}

/** The words on an arrow out of a diamond. */
function edgeLabel(g: FlowGraph, e: FlowEdge) {
  const from = g.nodes.find((n) => n.id === e.from);
  if (from?.kind === 'check') return e.kind === 'no' ? 'FAIL' : 'PASS';
  if (from?.kind === 'approve') return e.kind === 'no' ? 'NO' : 'YES';
  return '';
}

const KIND_WORD: Record<string, string> = { plan: 'Plans', build: 'Builds', lead: 'Leads' };

export function flowCanvas(graph: () => FlowGraph, hooks: CanvasHooks, readOnly = false): FlowCanvas {
  const root = svg('svg', { class: 'fe-svg', role: 'application', 'aria-label': 'Workflow diagram' });
  const element = document.createElement('div');
  element.className = 'fe-canvas' + (readOnly ? ' ro' : '');
  element.tabIndex = -1;
  element.append(root);
  const defs = svg('defs');
  for (const [id, cls] of [['fe-arrow', 'fe-head'], ['fe-arrow-no', 'fe-head no'], ['fe-arrow-on', 'fe-head on']]) {
    const m = svg('marker', { id, viewBox: '0 0 10 10', refX: 8, refY: 5, markerWidth: 8, markerHeight: 8, orient: 'auto-start-reverse' });
    m.append(svg('path', { d: 'M0 0L10 5L0 10z', class: cls }));
    defs.append(m);
  }
  root.append(defs);
  const view = svg('g');
  root.append(view);

  let tx = 40;
  let ty = 20;
  let k = 1;
  let sel: Selection = null;
  let marked = new Set<string>();
  let fitted = false;

  const applyView = () => {
    view.setAttribute('transform', `translate(${tx} ${ty}) scale(${k})`);
    element.style.backgroundSize = `${GRID * k}px ${GRID * k}px`;
    element.style.backgroundPosition = `${tx}px ${ty}px`;
  };
  const toWorld = (cx: number, cy: number) => {
    const r = element.getBoundingClientRect();
    return { x: (cx - r.left - tx) / k, y: (cy - r.top - ty) / k };
  };
  const hit = (p: { x: number; y: number }, skip?: string) =>
    [...graph().nodes].reverse().find((n) => n.id !== skip && n.kind !== 'note' && p.x >= n.x && p.x <= n.x + sizeOf(n).w && p.y >= n.y && p.y <= n.y + sizeOf(n).h);

  function drawNode(n: FlowNode): SVGGElement {
    const { w, h } = sizeOf(n);
    const g = svg('g', { class: `fe-node fe-${n.kind}${sel?.node === n.id ? ' on' : ''}${marked.has(n.id) ? ' bad' : ''}`, 'data-id': n.id, transform: `translate(${n.x} ${n.y})` });
    const cx = w / 2;
    if (n.kind === 'check' || n.kind === 'approve') {
      g.append(svg('path', { d: `M${cx} 0 L${w} ${h / 2} L${cx} ${h} L0 ${h / 2} Z`, class: 'fe-shape' }));
      const title = n.kind === 'approve' ? 'You approve?' : (n.title || 'Check') + '?';
      const lines = wrap(title, w * 0.56, 12.5, 2);
      const sub = n.kind === 'check' ? n.role : 'you decide';
      const top = h / 2 - (lines.length * 15 + (sub ? 13 : 0)) / 2 + 11;
      lines.forEach((l, i) => g.append(svg('text', { x: cx, y: top + i * 15, class: 'fe-title mid' }, l)));
      if (sub) g.append(svg('text', { x: cx, y: top + lines.length * 15, class: 'fe-sub mid' }, wrap(sub, w * 0.5, 11, 1)[0]));
    } else if (n.kind === 'start' || n.kind === 'end') {
      g.append(svg('rect', { width: w, height: h, rx: h / 2, class: 'fe-shape' }));
      g.append(svg('text', { x: cx, y: h / 2 + 4.5, class: 'fe-title mid' }, n.kind === 'start' ? 'Start' : 'Done'));
    } else if (n.kind === 'note') {
      g.append(svg('rect', { width: w, height: h, rx: 6, class: 'fe-shape' }));
      let y = 20;
      if (n.title) {
        g.append(svg('text', { x: 12, y: 24, class: 'fe-note-title' }, wrap(n.title, w - 24, 15, 1)[0]));
        y = 46;
      }
      wrap(n.text, w - 24, 12, 12).forEach((l, i) => l && g.append(svg('text', { x: 12, y: y + i * 17, class: 'fe-note-text' }, l)));
    } else {
      g.append(svg('rect', { width: w, height: h, rx: 10, class: 'fe-shape' }));
      g.append(svg('rect', { width: 4, height: h - 20, x: 0, y: 10, rx: 2, class: `fe-band ${n.does ?? 'build'}` }));
      g.append(svg('text', { x: 14, y: 22, class: 'fe-title' }, wrap(n.title || 'Untitled step', w - 28, 13, 1)[0]));
      const who = [n.role, KIND_WORD[n.does ?? 'build'], n.ask ? 'asks you first' : ''].filter(Boolean).join(' · ');
      g.append(svg('text', { x: 14, y: 39, class: 'fe-sub' }, wrap(who, w - 28, 11, 1)[0]));
      wrap(n.text || 'No description yet', w - 28, 11.5, 2).forEach((l, i) => g.append(svg('text', { x: 14, y: 58 + i * 15, class: 'fe-desc' + (n.text ? '' : ' empty') }, l)));
    }
    if (!readOnly && n.kind !== 'note' && n.kind !== 'end') {
      for (const side of SIDES) {
        const p = anchor(n, side);
        g.append(svg('circle', { cx: p.x - n.x, cy: p.y - n.y, r: 5.5, class: 'fe-handle', 'data-side': side }));
      }
    }
    return g;
  }

  function render() {
    const g = graph();
    const byId = new Map(g.nodes.map((n) => [n.id, n]));
    const edges = svg('g', { class: 'fe-edges' });
    let lane = 0;
    for (const e of g.edges) {
      const a = byId.get(e.from);
      const b = byId.get(e.to);
      if (!a || !b) continue;
      const r = route(a, b, e.kind, e.kind === 'no' || b.y < a.y ? lane++ : 0, g.nodes);
      const on = sel?.edge === e.id;
      const group = svg('g', { class: `fe-edge ${e.kind}${on ? ' on' : ''}`, 'data-edge': e.id });
      group.append(svg('path', { d: r.d, class: 'fe-hit' }));
      group.append(svg('path', { d: r.d, class: 'fe-line', 'marker-end': `url(#${on ? 'fe-arrow-on' : e.kind === 'no' ? 'fe-arrow-no' : 'fe-arrow'})` }));
      const text = edgeLabel(g, e);
      if (text) group.append(svg('text', { x: r.lx, y: r.ly, class: `fe-tag ${e.kind}` }, text));
      edges.append(group);
    }
    const nodes = svg('g', { class: 'fe-nodes' });
    // Notes under everything else.
    for (const n of [...g.nodes].sort((a, b) => Number(b.kind === 'note') - Number(a.kind === 'note'))) nodes.append(drawNode(n));
    // The selected shape on top of the rest; arrows under the shapes.
    nodes.append(...[...nodes.children].filter((c) => c.classList.contains('on')));
    view.replaceChildren(edges, nodes);
    applyView();
  }

  function fit() {
    const g = graph();
    const r = element.getBoundingClientRect();
    if (!g.nodes.length || !r.width || !r.height) return;
    const minX = Math.min(...g.nodes.map((n) => n.x));
    const minY = Math.min(...g.nodes.map((n) => n.y));
    const maxX = Math.max(...g.nodes.map((n) => n.x + sizeOf(n).w)) + 60;
    const maxY = Math.max(...g.nodes.map((n) => n.y + sizeOf(n).h));
    // Small enough to see it whole, but not so small the words can't be read: a tall one scrolls.
    const whole = Math.min(1, (r.width - 48) / (maxX - minX), (r.height - 48) / (maxY - minY));
    k = Math.max(readOnly ? 0.45 : 0.75, Math.min(whole, (r.width - 48) / (maxX - minX)));
    tx = (r.width - (maxX - minX) * k) / 2 - minX * k;
    ty = Math.max(24, (r.height - (maxY - minY) * k) / 2) - minY * k;
    fitted = true;
    applyView();
  }
  new ResizeObserver(() => !fitted && fit()).observe(element);

  function zoomAt(f: number, cx: number, cy: number) {
    const r = element.getBoundingClientRect();
    const nk = Math.min(2.5, Math.max(0.2, k * f));
    const px = cx - r.left;
    const py = cy - r.top;
    tx = px - ((px - tx) * nk) / k;
    ty = py - ((py - ty) * nk) / k;
    k = nk;
    fitted = true;
    applyView();
  }

  function setSelection(s: Selection) {
    sel = s;
    render();
    hooks.select(s);
  }

  /** Connects from to to, as the next step or, out of a diamond that has its way on already, as its NO. */
  function connect(from: FlowNode, to: FlowNode) {
    const g = graph();
    if (to.kind === 'start' || to.kind === 'note' || from.id === to.id) return;
    if (g.edges.some((e) => e.from === from.id && e.to === to.id)) return;
    const diamond = from.kind === 'check' || from.kind === 'approve';
    const kind = diamond && outOf(g, from.id, 'next').length && !outOf(g, from.id, 'no').length ? 'no' : 'next';
    hooks.before();
    const e: FlowEdge = { id: newId('e'), from: from.id, to: to.id, kind };
    g.edges.push(e);
    hooks.changed();
    setSelection({ edge: e.id });
  }

  /** A new shape of kind right after from, on its way on: what from led to now follows the new one, and everything below moves down to make room. */
  function insertAfter(from: FlowNode, kind: NodeKind): FlowNode {
    const g = graph();
    const f = sizeOf(from);
    const size = sizeOf({ kind } as FlowNode);
    // Centred under it exactly, so the arrow between them is straight.
    const n = freshNode(g, kind, from.x + f.w / 2 - size.w / 2, snap(from.y + f.h + 56));
    const room = size.h + 56;
    for (const m of g.nodes) if (m.y >= from.y + f.h) m.y += room;
    for (const e of outOf(g, from.id, 'next')) e.from = n.id;
    g.nodes.push(n);
    g.edges.push({ id: newId('e'), from: from.id, to: n.id, kind: 'next' });
    return n;
  }

  function add(kind: NodeKind, clientX?: number, clientY?: number): FlowNode {
    const g = graph();
    const from = sel?.node ? g.nodes.find((n) => n.id === sel!.node) : undefined;
    hooks.before();
    let n: FlowNode;
    if (clientX === undefined && from && kind !== 'note' && kind !== 'start' && from.kind !== 'note' && from.kind !== 'end') n = insertAfter(from, kind);
    else if (kind === 'note' && clientX === undefined && g.nodes.length) {
      // A note goes beside the diagram, not on top of it.
      n = freshNode(g, kind, snap(Math.max(...g.nodes.map((m) => m.x + sizeOf(m).w)) + 60), snap(Math.min(...g.nodes.map((m) => m.y))));
      g.nodes.push(n);
    } else {
      const size = sizeOf({ kind } as FlowNode);
      const r = element.getBoundingClientRect();
      const p = clientX !== undefined && clientY !== undefined ? toWorld(clientX, clientY) : toWorld(r.left + r.width / 2, r.top + r.height / 2);
      n = freshNode(g, kind, snap(p.x - size.w / 2), snap(p.y - size.h / 2));
      g.nodes.push(n);
    }
    hooks.changed();
    setSelection({ node: n.id });
    return n;
  }

  // ---- The pointer: move, connect, pan --------------------------------------------------------
  type Drag =
    | { kind: 'move'; node: FlowNode; dx: number; dy: number; moved: boolean; sx: number; sy: number }
    | { kind: 'link'; node: FlowNode; side: Side; line: SVGPathElement; sx: number; sy: number; moved: boolean }
    | { kind: 'pan'; sx: number; sy: number; tx: number; ty: number; moved: boolean };
  let drag: Drag | null = null;

  root.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    element.focus({ preventScroll: true });
    const t = e.target as Element;
    const nodeEl = t.closest('.fe-node') as SVGGElement | null;
    const edgeEl = t.closest('.fe-edge') as SVGGElement | null;
    const g = graph();
    if (!readOnly && t.classList.contains('fe-handle') && nodeEl) {
      const node = g.nodes.find((n) => n.id === nodeEl.dataset.id)!;
      const side = (t as SVGElement).dataset.side as Side;
      const line = svg('path', { class: 'fe-line fe-rubber', 'marker-end': 'url(#fe-arrow-on)' });
      view.append(line);
      drag = { kind: 'link', node, side, line, sx: e.clientX, sy: e.clientY, moved: false };
    } else if (!readOnly && nodeEl) {
      const node = g.nodes.find((n) => n.id === nodeEl.dataset.id)!;
      const p = toWorld(e.clientX, e.clientY);
      drag = { kind: 'move', node, dx: p.x - node.x, dy: p.y - node.y, moved: false, sx: e.clientX, sy: e.clientY };
      if (sel?.node !== node.id) setSelection({ node: node.id });
    } else if (!readOnly && edgeEl) {
      setSelection({ edge: edgeEl.dataset.edge });
      return;
    } else {
      drag = { kind: 'pan', sx: e.clientX, sy: e.clientY, tx, ty, moved: false };
      element.classList.add('panning');
    }
    root.setPointerCapture(e.pointerId);
    e.preventDefault();
  });

  root.addEventListener('pointermove', (e) => {
    if (!drag) return;
    const far = Math.hypot(e.clientX - drag.sx, e.clientY - drag.sy) > 4;
    if (drag.kind === 'pan') {
      tx = drag.tx + e.clientX - drag.sx;
      ty = drag.ty + e.clientY - drag.sy;
      drag.moved ||= far;
      fitted = true;
      return applyView();
    }
    if (drag.kind === 'move') {
      if (!drag.moved && !far) return;
      if (!drag.moved) hooks.before();
      drag.moved = true;
      const p = toWorld(e.clientX, e.clientY);
      const w = sizeOf(drag.node).w;
      drag.node.x = snap(p.x - drag.dx + w / 2) - w / 2;
      drag.node.y = snap(p.y - drag.dy);
      return render();
    }
    drag.moved ||= far;
    const s = anchor(drag.node, drag.side);
    const p = toWorld(e.clientX, e.clientY);
    const over = hit(p, drag.node.id);
    const end = over ? { x: over.x + sizeOf(over).w / 2, y: over.y + (over.y > s.y ? 0 : sizeOf(over).h) } : p;
    drag.line.setAttribute('d', `M${s.x} ${s.y} L${end.x} ${end.y}`);
    element.classList.toggle('linking', true);
  });

  root.addEventListener('pointerup', (e) => {
    const d = drag;
    drag = null;
    element.classList.remove('panning', 'linking');
    if (!d) return;
    if (d.kind === 'pan') {
      if (!d.moved && sel) setSelection(null);
      return;
    }
    if (d.kind === 'move') {
      if (d.moved) hooks.changed();
      return;
    }
    d.line.remove();
    const p = toWorld(e.clientX, e.clientY);
    const over = hit(p, d.node.id);
    if (over) return connect(d.node, over);
    // A click on the bottom dot: the next step, put in on the way on.
    if (!d.moved && d.side === 'bottom') {
      hooks.before();
      const n = insertAfter(d.node, 'process');
      hooks.changed();
      return setSelection({ node: n.id });
    }
    // Into empty space, or a click on a side dot: a new step there, connected.
    const size = sizeOf({ kind: 'process' } as FlowNode);
    const f = sizeOf(d.node);
    const at = d.moved
      ? { x: p.x - size.w / 2, y: p.y - size.h / 2 }
      : d.side === 'bottom'
        ? { x: d.node.x + f.w / 2 - size.w / 2, y: d.node.y + f.h + 56 }
        : d.side === 'top'
          ? { x: d.node.x + f.w / 2 - size.w / 2, y: d.node.y - size.h - 56 }
          : d.side === 'right'
            ? { x: d.node.x + f.w + 60, y: d.node.y + f.h / 2 - size.h / 2 }
            : { x: d.node.x - size.w - 60, y: d.node.y + f.h / 2 - size.h / 2 };
    const g = graph();
    hooks.before();
    const n = freshNode(g, 'process', snap(at.x), snap(at.y));
    g.nodes.push(n);
    const diamond = d.node.kind === 'check' || d.node.kind === 'approve';
    g.edges.push({ id: newId('e'), from: d.node.id, to: n.id, kind: diamond && outOf(g, d.node.id, 'next').length ? 'no' : 'next' });
    hooks.changed();
    setSelection({ node: n.id });
  });

  root.addEventListener('dblclick', (e) => {
    if (readOnly) return;
    const nodeEl = (e.target as Element).closest('.fe-node') as SVGGElement | null;
    if (nodeEl?.dataset.id) return hooks.edit(nodeEl.dataset.id);
    if (!(e.target as Element).closest('.fe-edge')) add('process', e.clientX, e.clientY);
  });

  element.addEventListener(
    'wheel',
    (e) => {
      e.preventDefault();
      if (e.ctrlKey || e.metaKey) return zoomAt(Math.exp(-e.deltaY * 0.01), e.clientX, e.clientY);
      tx -= e.deltaX;
      ty -= e.deltaY;
      fitted = true;
      applyView();
    },
    { passive: false },
  );

  // Shapes dragged in from the palette.
  element.addEventListener('dragover', (e) => {
    if (!readOnly && e.dataTransfer?.types.includes('text/x-flow-shape')) e.preventDefault();
  });
  element.addEventListener('drop', (e) => {
    const kind = e.dataTransfer?.getData('text/x-flow-shape') as NodeKind;
    if (!kind || readOnly) return;
    e.preventDefault();
    sel = null;
    add(kind, e.clientX, e.clientY);
  });

  render();
  return {
    element,
    render,
    selected: () => sel,
    setSelection,
    zoomBy: (f) => {
      const r = element.getBoundingClientRect();
      zoomAt(f, r.left + r.width / 2, r.top + r.height / 2);
    },
    fit,
    zoom: () => k,
    add,
    mark: (ids) => {
      marked = new Set(ids);
      render();
    },
  };
}
