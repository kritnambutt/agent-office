import test, { type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { projectCommand, suggestedRoles } from '../src/shared/project.js';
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

const settle = () => new Promise<void>((resolve) => setImmediate(resolve));
