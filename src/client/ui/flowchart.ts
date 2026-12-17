// A stages workflow drawn as a flowchart: each stage of work a box, each check and each approval a
// diamond with YES going down and NO going back to the stage it names, the way people sketch a
// process. Settings › Workflows shows it while you edit one; a run's window lights up where it is.

import { backOf, stagesOf } from '../../shared/project';
import type { RoleKind } from '../../shared/protocol';
import './flowchart.css';

interface Role {
  role: string;
  stage?: string;
  kind?: RoleKind;
  ask?: boolean;
  approve?: boolean;
  back?: string;
}

const NS = 'http://www.w3.org/2000/svg';
const BOX_W = 230;
const BOX_H = 46;
const DIA_W = 190;
const DIA_H = 66;
const GAP = 24;
const LANE = 16;
const PAD = 14;

function el<K extends keyof SVGElementTagNameMap>(tag: K, attrs: Record<string, string | number>, text?: string): SVGElementTagNameMap[K] {
  const e = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  if (text !== undefined) e.textContent = text;
  return e;
}

const clip = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1) + '…' : s);

/** The flowchart. states: each stage's state ('done', 'now', 'waiting', 'failed', 'next'), for a run. */
export function flowchart(roles: Role[], states?: string[]): SVGSVGElement {
  const stages = stagesOf(roles);
  type Node = { kind: 'start' | 'end' | 'box' | 'decision'; y: number; h: number; label: string; sub?: string; stage: number; back?: number };
  const nodes: Node[] = [];
  let y = PAD;
  const put = (n: Omit<Node, 'y'>) => {
    nodes.push({ ...n, y });
    y += n.h + GAP;
  };
  put({ kind: 'start', h: 30, label: 'Start', stage: -1 });
  stages.forEach((s, j) => {
    const who = s.roles.map((i) => roles[i].role).join(' + ');
    const back = backOf(roles, stages, j);
    if (s.check) {
      put({ kind: 'decision', h: DIA_H, label: clip(s.name, 22) + '?', sub: clip(who, 22), stage: j, back });
      return;
    }
    const asks = s.roles.some((i) => roles[i].ask);
    put({ kind: 'box', h: BOX_H, label: clip(s.name, 28), sub: clip((asks ? 'with you · ' : '') + who, 34), stage: j });
    if (s.roles.some((i) => roles[i].approve)) put({ kind: 'decision', h: DIA_H, label: 'You approve?', sub: clip(s.name, 26), stage: j, back });
  });
  put({ kind: 'end', h: 30, label: 'Done', stage: -1 });
  const loops = nodes.filter((n) => n.kind === 'decision').length;
  const cx = PAD + BOX_W / 2;
  const width = PAD * 2 + BOX_W + 34 + loops * LANE;
  const height = y - GAP + PAD;
  const svg = el('svg', { viewBox: `0 0 ${width} ${height}`, width, height, class: 'fc', role: 'img', 'aria-label': 'Workflow as a flowchart' });
  // Its size inline: pages may size every svg as an icon.
  svg.style.width = `${width}px`;
  svg.style.height = 'auto';
  const defs = el('defs', {});
  const marker = el('marker', { id: 'fc-arrow', viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto-start-reverse' });
  marker.append(el('path', { d: 'M0 0L10 5L0 10z', class: 'fc-head' }));
  defs.append(marker);
  svg.append(defs);
  const arrow = (d: string, cls = '') => svg.append(el('path', { d, class: `fc-line ${cls}`, 'marker-end': 'url(#fc-arrow)' }));
  // Down the middle: each node to the next (a decision's way down is YES).
  nodes.forEach((n, k) => {
    const next = nodes[k + 1];
    if (!next) return;
    arrow(`M${cx} ${n.y + n.h} V${next.y - 1}`, n.kind === 'decision' ? 'fc-yes' : '');
    if (n.kind === 'decision') svg.append(el('text', { x: cx + 8, y: n.y + n.h + 15, class: 'fc-tag fc-yes-tag' }, n.label === 'You approve?' ? 'YES' : 'PASS'));
  });
  // NO: out of the decision's right corner, up a lane of its own, into the stage it goes back to.
  let lane = 0;
  for (const n of nodes) {
    if (n.kind !== 'decision' || n.back === undefined || n.back < 0) continue;
    const target = nodes.find((m) => m.kind === 'box' && m.stage === n.back);
    if (!target) continue;
    const x = PAD + BOX_W + 22 + lane++ * LANE;
    const from = n.y + n.h / 2;
    const to = target.y + target.h / 2 + (lane % 2 ? -6 : 6);
    arrow(`M${cx + DIA_W / 2} ${from} H${x} V${to} H${cx + BOX_W / 2 + 1}`, 'fc-no');
    svg.append(el('text', { x: cx + DIA_W / 2 + 4, y: from - 5, class: 'fc-tag fc-no-tag' }, n.label === 'You approve?' ? 'NO' : 'FAIL'));
  }
  for (const n of nodes) {
    const state = n.stage >= 0 && states ? states[n.stage] ?? '' : '';
    const g = el('g', { class: `fc-node fc-${n.kind} ${state}` });
    if (n.kind === 'decision') {
      const top = n.y;
      g.append(el('path', { d: `M${cx} ${top} L${cx + DIA_W / 2} ${top + n.h / 2} L${cx} ${top + n.h} L${cx - DIA_W / 2} ${top + n.h / 2} Z`, class: 'fc-shape' }));
    } else {
      const w = n.kind === 'box' ? BOX_W : 110;
      g.append(el('rect', { x: cx - w / 2, y: n.y, width: w, height: n.h, rx: n.kind === 'box' ? 8 : n.h / 2, class: 'fc-shape' }));
    }
    const mid = n.y + n.h / 2;
    g.append(el('text', { x: cx, y: n.sub ? mid - 3 : mid + 4, class: 'fc-label' }, n.label));
    if (n.sub) g.append(el('text', { x: cx, y: mid + 12, class: 'fc-sub' }, n.sub));
    svg.append(g);
  }
  return svg;
}
