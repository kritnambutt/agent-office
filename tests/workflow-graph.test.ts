// The workflow editor's diagram (src/client/harness/flow-editor/graph.ts): every built-in workflow
// drawn and read back runs the same, places are kept, and a drawing that can't run says why.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { backOf, stagesOf } from '../src/shared/project.js';
import type { Workflow } from '../src/shared/protocol.js';
import { fromWorkflow, outOf, toWorkflow, type FlowGraph } from '../src/client/harness/flow-editor/graph.js';

const builtins = JSON.parse(readFileSync(path.join(import.meta.dirname, '..', 'internal', 'workflow', 'builtin.json'), 'utf8')) as Workflow[];

/** How a stages roster runs: each stage's name, roles, kinds, asks and approvals, and where its NO goes. */
function runs(w: Workflow) {
  const stages = stagesOf(w.roles);
  return stages.map((s, j) => ({
    name: s.name,
    roles: s.roles.map((i) => {
      const r = w.roles[i];
      return { role: r.role, focus: r.focus, kind: r.kind, ask: !!r.ask, approve: !!r.approve, prefer: r.prefer ?? [] };
    }),
    back: s.check || s.roles.some((i) => w.roles[i].approve) ? backOf(w.roles, stages, j) : null,
  }));
}

test('every built-in workflow reads back from its diagram as the same run', () => {
  for (const w of builtins) {
    const { workflow, problems } = toWorkflow(fromWorkflow(w));
    assert.deepEqual(problems.filter((p) => p.error), [], w.name);
    assert.ok(workflow, w.name);
    if (w.shape === 'stages') assert.deepEqual(runs(workflow), runs(w), w.name);
    else assert.deepEqual(workflow.roles.map((r) => r.role), w.roles.map((r) => r.role), w.name);
    assert.equal(workflow.name, w.name);
    assert.equal(workflow.shape, w.shape);
  }
});

test('the project workflow draws its approvals and NO arrows like the flowchart it came from', () => {
  const g = fromWorkflow(builtins.find((w) => w.name === 'project')!);
  const approvals = g.nodes.filter((n) => n.kind === 'approve');
  assert.equal(approvals.length, 2);
  const concept = approvals[0];
  const no = outOf(g, concept.id, 'no')[0];
  assert.equal(g.nodes.find((n) => n.id === no.to)!.title, 'Brainstorm');
});

test('places on the diagram are kept, and a new step is placed below the one before it', () => {
  const w = builtins.find((x) => x.name === 'web-app')!;
  const g = fromWorkflow(w);
  const spec = g.nodes.find((n) => n.role === 'Spec writer')!;
  spec.x = 900;
  spec.y = 777;
  const saved = toWorkflow(g).workflow!;
  assert.deepEqual(saved.layout!.find((s) => s.id === 'role:spec writer'), { id: 'role:spec writer', x: 900, y: 777 });
  const again = fromWorkflow(saved);
  assert.deepEqual([again.nodes.find((n) => n.role === 'Spec writer')!.x, again.nodes.find((n) => n.role === 'Spec writer')!.y], [900, 777]);
  // The AI adds a step after the spec's approval: it lands under it, and what follows moves down.
  const roles = [...saved.roles];
  roles.splice(2, 0, { role: 'Designer', focus: 'Draw the screens', kind: 'build', stage: 'Design' });
  const grown = fromWorkflow({ ...saved, roles });
  const designer = grown.nodes.find((n) => n.role === 'Designer')!;
  const planner = grown.nodes.find((n) => n.role === 'Planner')!;
  const oldPlanner = again.nodes.find((n) => n.role === 'Planner')!;
  const approval = grown.nodes.find((n) => n.kind === 'approve')!;
  assert.ok(designer.y > approval.y, 'below the step before it');
  assert.ok(planner.y > oldPlanner.y, 'the plan moved down');
});

test('notes are kept as headings and text', () => {
  const w = { ...builtins.find((x) => x.name === 'bugfix')!, notes: [{ text: 'Bugs\nOne worker keeps the context.', x: 500, y: 40, title: true }] };
  const g = fromWorkflow(w);
  const note = g.nodes.find((n) => n.kind === 'note')!;
  assert.equal(note.title, 'Bugs');
  assert.equal(note.text, 'One worker keeps the context.');
  assert.deepEqual(toWorkflow(g).workflow!.notes, w.notes);
});

function simple(): FlowGraph {
  return fromWorkflow({
    name: 'x', label: 'X', about: '', keywords: [], shape: 'stages',
    roles: [
      { role: 'Writer', focus: '', kind: 'build', stage: 'Write' },
      { role: 'Checker', focus: '', kind: 'verify', stage: 'Check' },
    ],
  });
}
const errors = (g: FlowGraph) => toWorkflow(g).problems.filter((p) => p.error).map((p) => p.text);

test('a drawing that can’t run says why', () => {
  // A step on its own.
  let g = simple();
  g.nodes.push({ id: 'lone', kind: 'process', x: 0, y: 0, title: 'Lonely', role: 'Loner', text: '' });
  assert.match(errors(g).join(' '), /“Lonely” isn’t connected/);
  // Arrows round in a circle.
  g = simple();
  const writer = g.nodes.find((n) => n.role === 'Writer')!;
  const checker = g.nodes.find((n) => n.role === 'Checker')!;
  g.edges = g.edges.filter((e) => e.from !== checker.id);
  g.edges.push({ id: 'loop', from: checker.id, to: writer.id, kind: 'next' });
  assert.match(errors(g).join(' '), /round in a circle/);
  // Two steps side by side that go different ways.
  g = simple();
  const start = g.nodes.find((n) => n.kind === 'start')!;
  const end = g.nodes.find((n) => n.kind === 'end')!;
  g.nodes.push({ id: 'side', kind: 'process', x: 0, y: 0, title: 'Write', role: 'Other writer', text: '' });
  g.edges.push({ id: 'a', from: start.id, to: 'side', kind: 'next' }, { id: 'b', from: 'side', to: end.id, kind: 'next' });
  assert.match(errors(g).join(' '), /same next step/);
  // The same worker twice.
  g = simple();
  g.nodes.find((n) => n.role === 'Checker')!.role = 'writer';
  assert.match(errors(g).join(' '), /both done by/);
  // No Done.
  g = simple();
  g.nodes = g.nodes.filter((n) => n.kind !== 'end');
  assert.match(errors(g).join(' '), /one Done/);
});

test('parallel steps become one stage, and a FAIL arrow names where it goes back to', () => {
  const g = simple();
  const start = g.nodes.find((n) => n.kind === 'start')!;
  const writer = g.nodes.find((n) => n.role === 'Writer')!;
  const checker = g.nodes.find((n) => n.role === 'Checker')!;
  g.nodes.push({ id: 'art', kind: 'process', x: 0, y: 0, title: 'Draw', role: 'Artist', text: 'Pictures', does: 'build' });
  g.edges.push({ id: 'a', from: start.id, to: 'art', kind: 'next' }, { id: 'b', from: 'art', to: checker.id, kind: 'next' });
  g.edges = g.edges.filter((e) => !(e.from === checker.id && e.kind === 'no'));
  g.edges.push({ id: 'c', from: checker.id, to: 'art', kind: 'no' });
  const w = toWorkflow(g).workflow!;
  assert.deepEqual(w.roles.map((r) => [r.role, r.stage, r.back]), [['Writer', 'Write + Draw', undefined], ['Artist', 'Write + Draw', undefined], ['Checker', 'Check', 'Write + Draw']]);
  assert.ok(writer);
});
