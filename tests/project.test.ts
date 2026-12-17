import test, { type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { fitsMode, kindOf, laneNote, projectCommand, roleStage, rolesFrom, suggestedRoles } from '../src/shared/project.js';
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
