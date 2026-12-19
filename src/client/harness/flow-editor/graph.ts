// The workflow editor's diagram (docs/workflows.md): a workflow as boxes and arrows, the way people
// draw a process. A process box is one worker doing a stage of work (its title is the stage, its
// description what the worker does), a Check diamond is a worker who says PASS or FAIL, a "You
// approve?" diamond is the run waiting for the person, and notes are text that isn't part of the run.
// fromWorkflow draws a saved workflow; toWorkflow reads the drawing back into the roles the office
// runs, and says what in it can't run. No DOM here, so the tests can check both ways.

import { backOf, stagesOf } from '../../../shared/project';
import type { AgentProvider, RoleKind, Workflow, WorkflowRole, WorkflowSpot } from '../../../shared/protocol';

export type NodeKind = 'start' | 'end' | 'process' | 'check' | 'approve' | 'note';
export type EdgeKind = 'next' | 'no';

export interface FlowNode {
  /** The editor's own, stable while it's open. */
  id: string;
  kind: NodeKind;
  /** Top left corner, in diagram units. */
  x: number;
  y: number;
  /** The stage's name (process and check); a note's heading. */
  title: string;
  /** Who does it: the role's name (process and check). */
  role: string;
  /** What it does: the role's focus; a note's text. */
  text: string;
  /** What a process does: plan, build or lead. */
  does?: Exclude<RoleKind, 'verify'>;
  prefer?: AgentProvider[];
  /** Talks with the person before it hands off. */
  ask?: boolean;
}

export interface FlowEdge {
  id: string;
  from: string;
  to: string;
  /** next: the way on (YES or PASS out of a diamond); no: a diamond's NO or FAIL, back to earlier work. */
  kind: EdgeKind;
}

export type FlowMeta = Omit<Workflow, 'roles' | 'layout' | 'notes' | 'source'>;

export interface FlowGraph {
  meta: FlowMeta;
  nodes: FlowNode[];
  edges: FlowEdge[];
}

export interface Problem {
  text: string;
  node?: string;
  /** An error keeps it from being saved; the rest only say what will happen. */
  error: boolean;
}

/** How big each kind of shape is drawn; a note grows with its text. */
export const SIZE: Record<NodeKind, { w: number; h: number }> = {
  start: { w: 120, h: 40 },
  end: { w: 120, h: 40 },
  process: { w: 220, h: 86 },
  check: { w: 210, h: 104 },
  approve: { w: 170, h: 92 },
  note: { w: 240, h: 56 },
};

export const MAX_TEXT = { title: 40, role: 40, text: 240, note: 500 };

const GAP_Y = 56;
const GAP_X = 36;
const LEFT = 80;

let counter = 0;
export const newId = (p = 'n') => `${p}${Date.now().toString(36)}${(counter++).toString(36)}`;

/** A note's height for its text: a heading line and about 34 characters to a line after it. */
export function sizeOf(n: FlowNode) {
  if (n.kind !== 'note') return SIZE[n.kind];
  const lines = n.text ? n.text.split('\n').reduce((a, l) => a + Math.max(1, Math.ceil(l.length / 34)), 0) : 0;
  return { w: SIZE.note.w, h: Math.max(SIZE.note.h, (n.title ? 34 : 14) + lines * 17 + 10) };
}

/** Where a node's place is kept in Workflow.layout: a role's by its name, an approval's by its stage. */
function spotId(kind: NodeKind, role: string, stage: string) {
  if (kind === 'start' || kind === 'end') return kind;
  if (kind === 'approve') return 'approve:' + stage.toLowerCase();
  return 'role:' + role.toLowerCase();
}

const blank = (kind: NodeKind, extra: Partial<FlowNode> = {}): FlowNode => ({ id: newId(), kind, x: 0, y: 0, title: '', role: '', text: '', ...extra });

/** A new shape of kind, with a role name nobody in g has yet. */
export function freshNode(g: FlowGraph, kind: NodeKind, x: number, y: number): FlowNode {
  const taken = new Set(g.nodes.map((n) => n.role.toLowerCase()));
  const name = (base: string) => {
    for (let i = 1; ; i++) if (!taken.has(`${base} ${i}`.toLowerCase())) return `${base} ${i}`;
  };
  if (kind === 'process') return blank(kind, { x, y, title: 'New step', role: name('Worker'), does: 'build' });
  if (kind === 'check') return blank(kind, { x, y, title: 'Check', role: name('Checker') });
  if (kind === 'note') return blank(kind, { x, y, title: 'Note', text: '' });
  return blank(kind, { x, y });
}

/** A workflow as a diagram: its saved places where it has them, laid out top to bottom where not. */
export function fromWorkflow(w: Workflow): FlowGraph {
  const { roles, layout, notes, source: _source, ...meta } = w;
  const g: FlowGraph = { meta: structuredClone({ ...meta, keywords: meta.keywords ?? [] }), nodes: [], edges: [] };
  const spots = new Map((layout ?? []).map((s) => [s.id, s]));
  const link = (from: string, to: string, kind: EdgeKind = 'next') => g.edges.push({ id: newId('e'), from, to, kind });
  const asNode = (r: WorkflowRole, stage: string) =>
    blank(r.kind === 'verify' ? 'check' : 'process', {
      title: stage,
      role: r.role,
      text: r.focus,
      ...(r.kind !== 'verify' ? { does: r.kind } : {}),
      ...(r.prefer?.length ? { prefer: [...r.prefer] } : {}),
      ...(r.ask ? { ask: true } : {}),
    });

  // Rows top to bottom, each a list of [node, the id its place is kept under].
  const rows: [FlowNode, string][][] = [];
  if (w.shape !== 'stages') {
    // Solo, team or swarm: the roles in their order, no arrows (the office doesn't follow any).
    (roles ?? []).forEach((r, i) => {
      if (i % 3 === 0) rows.push([]);
      const n = asNode(r, r.stage || r.role);
      rows.at(-1)!.push([n, spotId(n.kind, r.role, '')]);
    });
  } else {
    const stages = stagesOf(roles ?? []);
    const start = blank('start');
    const end = blank('end');
    rows.push([[start, 'start']]);
    let before = [start.id];
    /** Each stage's nodes, by stage. */
    const byStage: FlowNode[][] = [];
    const nos: [string, number][] = [];
    stages.forEach((s, j) => {
      const row = s.roles.map((i) => {
        const n = asNode(roles[i], s.name);
        return [n, spotId(n.kind, roles[i].role, s.name)] as [FlowNode, string];
      });
      rows.push(row);
      byStage.push(row.map(([n]) => n));
      for (const from of before) for (const [n] of row) link(from, n.id);
      before = row.map(([n]) => n.id);
      if (s.check) {
        // Each checker's FAIL goes where its own back says, else where the stage's does.
        for (const i of s.roles) {
          const own = roles[i].back ? stagesOf(roles).findIndex((t) => t.name.toLowerCase() === roles[i].back!.trim().toLowerCase()) : -1;
          const to = own >= 0 && own < j ? own : backOf(roles, stages, j);
          const n = row[s.roles.indexOf(i)][0];
          if (to >= 0) nos.push([n.id, to]);
        }
      }
      if (s.roles.some((i) => roles[i].approve)) {
        const a = blank('approve', { title: s.name });
        rows.push([[a, spotId('approve', '', s.name)]]);
        for (const from of before) link(from, a.id);
        before = [a.id];
        nos.push([a.id, backOf(roles, stages, j)]);
      }
    });
    rows.push([[end, 'end']]);
    for (const from of before) link(from, end.id);
    for (const [from, j] of nos) if (byStage[j]?.[0]) link(from, byStage[j][0].id, 'no');
  }

  // Places: saved ones as saved, the rest under the row before, pushing what follows down.
  let shift = 0;
  let bottom = 20;
  let centre = LEFT + SIZE.process.w;
  for (const row of rows) {
    const saved = row.filter(([, id]) => spots.has(id));
    const width = row.reduce((a, [n]) => a + sizeOf(n).w, 0) + GAP_X * (row.length - 1);
    if (saved.length) {
      for (const [n, id] of saved) {
        const s = spots.get(id)!;
        n.x = Math.round(s.x);
        n.y = Math.round(s.y + shift);
      }
      let x = Math.max(...saved.map(([n]) => n.x + sizeOf(n).w)) + GAP_X;
      for (const [n] of row) if (!saved.some(([m]) => m === n)) ((n.x = x), (n.y = saved[0][0].y), (x += sizeOf(n).w + GAP_X));
    } else {
      let x = centre - width / 2;
      for (const [n] of row) {
        n.x = Math.round(x);
        n.y = Math.round(bottom + GAP_Y);
        x += sizeOf(n).w + GAP_X;
      }
      if (rows.indexOf(row) === 0) for (const [n] of row) n.y = 20;
      // Whatever was saved below this row moves down to make room.
      if (spots.size) shift += Math.max(...row.map(([n]) => sizeOf(n).h)) + GAP_Y;
    }
    const top = Math.min(...row.map(([n]) => n.y));
    bottom = Math.max(...row.map(([n]) => n.y + sizeOf(n).h));
    centre = row.reduce((a, [n]) => a + n.x + sizeOf(n).w / 2, 0) / row.length;
    if (!Number.isFinite(top)) bottom = 20;
    g.nodes.push(...row.map(([n]) => n));
  }
  for (const note of notes ?? []) {
    const [title, ...rest] = note.title ? note.text.split('\n') : ['', note.text];
    g.nodes.push(blank('note', { x: Math.round(note.x), y: Math.round(note.y), title: title ?? '', text: rest.join('\n') }));
  }
  return g;
}

/** Arrows out of a node, of a kind. */
export const outOf = (g: FlowGraph, id: string, kind?: EdgeKind) => g.edges.filter((e) => e.from === id && (!kind || e.kind === kind));

const PHASE: Record<RoleKind, number> = { plan: 0, build: 1, lead: 2, verify: 3 };
const clip = (s: string, n: number) => (s.length > n ? s.slice(0, n).trimEnd() : s);
const sameSet = (a: string[], b: string[]) => a.length === b.length && a.every((x) => b.includes(x));

function roleOf(n: FlowNode, stage: string | undefined): WorkflowRole {
  const r: WorkflowRole = {
    role: clip((n.role || n.title).trim(), MAX_TEXT.role),
    focus: clip(n.text.trim(), MAX_TEXT.text),
    kind: n.kind === 'check' ? 'verify' : n.does ?? 'build',
  };
  if (n.prefer?.length) r.prefer = [...n.prefer];
  if (stage) r.stage = stage;
  if (n.ask && n.kind === 'process') r.ask = true;
  return r;
}

/** The name of the stage a row of boxes that work at the same time makes. */
function stageName(row: FlowNode[]) {
  const titles = [...new Set(row.map((n) => n.title.trim()).filter(Boolean))];
  const name = titles.length ? titles.join(' + ') : row.map((n) => n.role.trim()).join(' + ');
  return clip(name, MAX_TEXT.title);
}

const label = (n: FlowNode) => (n.kind === 'approve' ? '“You approve?”' : `“${n.title || n.role || n.kind}”`);

/** The drawing read back as a workflow, or what keeps it from running. */
export function toWorkflow(g: FlowGraph): { workflow?: Workflow; problems: Problem[] } {
  const problems: Problem[] = [];
  const err = (text: string, node?: string) => problems.push({ text, node, error: true });
  const note = (text: string, node?: string) => problems.push({ text, node, error: false });
  const byId = new Map(g.nodes.map((n) => [n.id, n]));
  const work = g.nodes.filter((n) => n.kind === 'process' || n.kind === 'check');
  const roles: WorkflowRole[] = [];
  const layout: WorkflowSpot[] = [];
  const spot = (n: FlowNode, id: string) => layout.push({ id, x: Math.round(n.x), y: Math.round(n.y) });
  const seen = new Map<string, string>();
  for (const n of work) {
    const who = (n.role || n.title).trim().toLowerCase();
    if (!who) err('Say who does this step.', n.id);
    else if (seen.has(who)) err(`Two steps are both done by “${n.role || n.title}”: give each its own “Who”.`, n.id);
    else seen.set(who, n.id);
  }

  if (g.meta.shape !== 'stages') {
    const order = [...work].sort((a, b) => PHASE[roleOf(a, undefined).kind] - PHASE[roleOf(b, undefined).kind] || a.y - b.y || a.x - b.x);
    for (const n of order) {
      roles.push(roleOf(n, undefined));
      spot(n, spotId(n.kind, roleOf(n, undefined).role, ''));
    }
    if (g.edges.length) note('Solo, team and swarm workflows don’t follow arrows. Choose Stages under How it runs to run the drawing in order.');
  } else {
    const visited = new Set<string>();
    const starts = g.nodes.filter((n) => n.kind === 'start');
    const ends = g.nodes.filter((n) => n.kind === 'end');
    if (starts.length !== 1) err('Put one Start on the diagram.');
    if (ends.length !== 1) err('Put one Done on the diagram.');
    if (starts.length === 1 && ends.length === 1) {
      const start = starts[0];
      const end = ends[0];
      spot(start, 'start');
      spot(end, 'end');
      const next = (n: FlowNode) => [...new Set(outOf(g, n.id, 'next').map((e) => e.to))];
      visited.add(start.id);
      /** Each stage's name, by the ids of its boxes, in order. */
      const stageOf = new Map<string, { name: string; index: number }>();
      const stageRoles: number[][] = [];
      const backs: [FlowNode, number[]][] = [];
      let row = next(start);
      let prev: FlowNode[] = [start];
      if (!row.length) err('Draw an arrow from Start to the first step.', start.id);
      for (let guard = 0; row.length && guard < 200; guard++) {
        const nodes = row.map((id) => byId.get(id)!).filter(Boolean);
        if (nodes.some((n) => n.kind === 'end')) {
          if (nodes.length > 1) err('An arrow goes to Done while another goes on: send them all to the same next step.', prev[0].id);
          visited.add(end.id);
          break;
        }
        const loop = nodes.find((n) => visited.has(n.id));
        if (loop) {
          err(`The arrows go round in a circle at ${label(loop)}. To go back, use a diamond’s NO arrow.`, loop.id);
          break;
        }
        nodes.forEach((n) => visited.add(n.id));
        const bad = nodes.find((n) => n.kind === 'start' || n.kind === 'note');
        if (bad) {
          err(`An arrow goes into ${bad.kind === 'start' ? 'Start' : 'a note'}.`, bad.id);
          break;
        }
        if (nodes.some((n) => n.kind === 'approve')) {
          if (nodes.length > 1) {
            err('“You approve?” has to be the only arrow out of the steps before it.', nodes[0].id);
            break;
          }
          const a = nodes[0];
          if (!stageRoles.length || prev.some((n) => n.kind === 'approve' || n.kind === 'start')) {
            err('Put “You approve?” right after a step.', a.id);
            break;
          }
          const last = stageRoles.at(-1)!;
          for (const i of last) roles[i].approve = true;
          spot(a, spotId('approve', '', roles[last[0]].stage ?? roles[last[0]].role));
          backs.push([a, last]);
          prev = [a];
          row = next(a);
          if (!row.length) err('Draw where YES goes from “You approve?”.', a.id);
          continue;
        }
        const checks = nodes.filter((n) => n.kind === 'check').length;
        if (checks && checks !== nodes.length) {
          err('Steps that work at the same time either all do the work or all check it.', nodes[0].id);
          break;
        }
        if (nodes.length > 4) err('At most 4 steps can work at the same time.', nodes[4].id);
        if (checks && !stageRoles.length) err('Start with a step that does the work: a check needs something to check.', nodes[0].id);
        const name = stageName(nodes);
        const index = stageRoles.length;
        const mine: number[] = [];
        for (const n of nodes) {
          stageOf.set(n.id, { name, index });
          mine.push(roles.length);
          roles.push(roleOf(n, name));
          spot(n, spotId(n.kind, roles.at(-1)!.role, name));
          if (n.kind === 'check') backs.push([n, [roles.length - 1]]);
          if (n.kind === 'process' && outOf(g, n.id, 'no').length) err('Only a diamond has a NO arrow.', n.id);
        }
        stageRoles.push(mine);
        const outs = nodes.map(next);
        const lost = nodes.find((_, k) => !outs[k].length);
        if (lost) {
          err(`${label(lost)} has no arrow out: connect it to the next step, or to Done.`, lost.id);
          break;
        }
        if (outs.some((o) => !sameSet(o, outs[0]))) {
          err(`${nodes.map(label).join(' and ')} work at the same time, so point them all at the same next step.`, nodes[1].id);
          break;
        }
        prev = nodes;
        row = outs[0];
      }
      if (!visited.has(end.id) && !problems.some((p) => p.error)) err('The arrows never reach Done.', end.id);
      // NO arrows: back to an earlier step of work.
      for (const [n, mine] of backs) {
        const nos = outOf(g, n.id, 'no');
        if (nos.length > 1) err(`${label(n)} has more than one NO arrow.`, n.id);
        const here = n.kind === 'approve' ? stageRoles.findIndex((s) => s === mine) : stageOf.get(n.id)?.index ?? -1;
        if (!nos.length) {
          note(n.kind === 'check' ? `${label(n)} has no FAIL arrow, so a FAIL goes back to the step before it.` : '“You approve?” has no NO arrow, so a NO does that step again.', n.id);
          continue;
        }
        const to = stageOf.get(nos[0].to);
        const target = byId.get(nos[0].to);
        if (!to || !target || target.kind !== 'process') {
          err(`${label(n)}’s ${n.kind === 'check' ? 'FAIL' : 'NO'} arrow has to go back to a step that does the work.`, n.id);
          continue;
        }
        if (to.index > here || (to.index === here && n.kind === 'check')) {
          err(`${label(n)}’s ${n.kind === 'check' ? 'FAIL' : 'NO'} arrow has to go back to an earlier step.`, n.id);
          continue;
        }
        for (const i of mine) roles[i].back = to.name;
      }
    }
    for (const n of g.nodes) {
      if ((n.kind === 'process' || n.kind === 'check' || n.kind === 'approve') && !visited.has(n.id) && !problems.some((p) => p.error && p.node === n.id))
        err(`${label(n)} isn’t connected: draw an arrow into it from the step before.`, n.id);
    }
    if (roles.length && roles.every((r) => r.kind === 'verify')) err('Someone has to do the work, not only check it.');
  }
  if (!work.length) err('Add at least one step.');
  if (roles.length > 12) err('A workflow can have at most 12 steps.');
  const notes = g.nodes
    .filter((n) => n.kind === 'note' && (n.title.trim() || n.text.trim()))
    .map((n) => ({ text: clip((n.title.trim() ? n.title.trim() + '\n' : '') + n.text.trim(), MAX_TEXT.note), x: Math.round(n.x), y: Math.round(n.y), ...(n.title.trim() ? { title: true } : {}) }));
  if (problems.some((p) => p.error)) return { problems };
  const meta = g.meta;
  const workflow: Workflow = {
    ...meta,
    name: meta.name.trim(),
    label: meta.label.trim(),
    about: meta.about.trim(),
    keywords: meta.keywords.map((k) => k.trim()).filter(Boolean),
    roles,
    layout,
    ...(notes.length ? { notes } : {}),
  };
  if (!workflow.guidance?.trim()) delete workflow.guidance;
  return { workflow, problems };
}

/** A fresh workflow to start from: Start, one step, Done. */
export function starter(): Workflow {
  return {
    name: 'my-workflow',
    label: 'My workflow',
    about: 'What kind of job this is for.',
    keywords: [],
    shape: 'stages',
    roles: [{ role: 'Worker', focus: 'Do the work.', kind: 'build', stage: 'Do the work' }],
    rounds: 2,
  };
}
