import test, { type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { budgetNote, doers, forkLines, fitsMode, kindOf, laneNote, projectCommand, roleStage, rolesFrom, sizedSwarm, suggestedRoles, SWARM_SIZES } from '../src/shared/project.js';
import type { AgentProvider, ProjectRequest, WorkerInfo } from '../src/shared/protocol.js';

const providers: AgentProvider[] = ['claude', 'opencode', 'codex', 'gemini'];
function request(mode: ProjectRequest['mode'] = 'swarm'): ProjectRequest {
  return { mode, goal: 'ทำปฏิทินจองห้อง', roles: suggestedRoles(mode, providers, { provider: 'claude', model: 'opus' }) };
}

test('commands preserve Thai text, pick installed CLIs and retain the office model', () => {
  assert.deepEqual(projectCommand(' /SWARM ทำปฏิทินจองห้อง\nพร้อมเทสต์ ', 'solo'), { mode: 'swarm', goal: 'ทำปฏิทินจองห้อง\nพร้อมเทสต์' });
  assert.deepEqual(projectCommand('/teamwork', 'solo'), { mode: 'solo', goal: '/teamwork' });
  assert.deepEqual(projectCommand('/team', 'swarm'), { mode: 'team', goal: '' });
  assert.equal(request('solo').roles.length, 1);
  assert.deepEqual(request().roles.map((r) => r.provider), ['claude', 'codex', 'gemini', 'claude']);
  assert.equal(request().roles[3].model, 'opus');
  assert.ok(suggestedRoles('team', ['opencode'], { provider: 'claude' }).every((r) => r.provider === 'opencode' && !r.model));
});

test('workflow roles keep their kinds, and the mode is judged by who does the work', () => {
  const roles = rolesFrom([
    { role: 'Developer', focus: 'Fix it.', kind: 'build', prefer: ['codex'] },
    { role: 'Checker', focus: 'Check it.', kind: 'verify' },
  ], ['claude', 'codex'], { provider: 'claude', model: 'opus' });
  assert.deepEqual(roles.map((r) => [r.kind, r.provider, r.model]), [['build', 'codex', undefined], ['verify', 'claude', 'opus']]);
  assert.equal(rolesFrom([{ role: 'A', focus: 'a', kind: 'build' }], [], { provider: 'claude' }).length, 0);
  assert.ok(fitsMode('solo', roles));
  assert.ok(!fitsMode('team', roles));
  assert.equal(roleStage(roles, 1), 'Verify');
  const legacy = suggestedRoles('swarm', providers, { provider: 'claude' });
  assert.deepEqual(legacy.map((_, i) => kindOf(legacy, i)), ['plan', 'build', 'build', 'lead']);
  assert.ok(fitsMode('swarm', legacy));
  assert.ok(!fitsMode('swarm', [...legacy, ...['a', 'b', 'c'].map(() => ({ kind: 'verify' as const }))]));
});

const settle = () => new Promise<void>((resolve) => setImmediate(resolve));

test('a role on a board says when it waits, goes quiet or stops without a handoff', () => {
  assert.equal(laneNote({ lane: 'working', idle: 1000 }), '');
  assert.equal(laneNote({ lane: 'waiting' }), 'waiting for a mention');
  assert.equal(laneNote({ lane: 'quiet', idle: 12 * 60_000 }), 'quiet 12 min');
  assert.equal(laneNote({ lane: 'stalled' }), 'stopped without a handoff');
  assert.equal(laneNote({ lane: 'stalled', report: 'done' }), '');
});

test('a swarm resizes to 3, 5 or 9 workers, keeping its planner, lead, builders and verifiers', () => {
  const roles = request('swarm').roles;
  const team = [...roles.map((r, i) => ({ ...r, kind: kindOf(roles, i) })), { role: 'Verifier', focus: 'Check', provider: 'claude' as const, kind: 'verify' as const }];
  for (const n of SWARM_SIZES) {
    const sized = sizedSwarm(team, n);
    assert.equal(doers(sized), n);
    assert.ok(fitsMode('swarm', sized), `size ${n}`);
    assert.equal(sized[0].role, 'Planner');
    assert.equal(sized.at(-1)?.role, 'Verifier');
    assert.equal(sized.at(-2)?.role, 'Lead');
    assert.equal(new Set(sized.map((r) => r.role)).size, sized.length);
  }
  const nine = sizedSwarm(team, 9);
  assert.deepEqual(nine.slice(1, 4).map((r) => r.role), ['Developer A', 'Developer B', 'Developer C']);
  assert.equal(nine[3].provider, nine[2].provider);
  assert.deepEqual(sizedSwarm(nine, 3).map((r) => r.role), ['Planner', 'Developer A', 'Lead', 'Verifier']);
  assert.equal(budgetNote({}), '');
  assert.equal(budgetNote({ budget: 5, spent: 1.234 }), '$1.23 of $5.00 spent');
  assert.deepEqual(forkLines({}), []);
  assert.deepEqual(forkLines({ forks: [{ by: 'Pixel', task: 'Fixtures', worker: { name: 'Lumen' }, report: 'done' }, { by: 'Pixel', task: 'x'.repeat(200), worker: { name: 'Byte' } }] }),
    ['✓ Lumen for Pixel: Fixtures', '… Byte for Pixel: ' + 'x'.repeat(119) + '…']);
});
