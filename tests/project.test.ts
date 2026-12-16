import test, { type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { projectCommand, suggestedRoles } from '../src/shared/project.js';
import type { AgentProvider, ProjectRequest, WorkerInfo } from '../src/shared/protocol.js';
import type { Ctx } from '../src/server/office/context.js';
import type { Floor } from '../src/server/floor.js';
import { readProject } from '../src/server/project/brief.js';
import { projectFor } from '../src/server/project/run.js';
import { gemini } from '../src/server/providers/gemini.js';
import { opencode } from '../src/server/providers/opencode.js';
import { configuredProvider } from '../src/server/agents.js';
import { projectHandlers } from '../src/server/ws/handlers/project.js';
import type { Client } from '../src/server/office/client.js';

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

test('validate the whole roster before launching and discard forged assignments', () => {
  const req = request();
  assert.equal(typeof readProject(req, ['claude']), 'string');
  for (const bad of [{ goal: ' ' }, { goal: 'a'.repeat(5001) }, { mode: 'team' }, { roles: [] }, { roles: [null] }]) {
    assert.equal(typeof readProject({ ...req, ...bad } as ProjectRequest, providers), 'string');
  }
  const last = req.roles[3];
  for (const patch of [{ role: 'planner' }, { provider: 'custom' }, { effort: 'unlimited' }, { model: '--bad' }, { focus: 4 }]) {
    const roles = [...req.roles.slice(0, 3), { ...last, ...patch }];
    assert.equal(typeof readProject({ ...req, roles } as ProjectRequest, providers), 'string');
  }
  Object.assign(last, { report: 'finished', worker: { id: 'forged' } });
  const checked = readProject(req, providers);
  assert.ok(typeof checked !== 'string');
  assert.ok(!('report' in checked.roles[3]) && !('worker' in checked.roles[3]));
});

function fixture(t: TestContext) {
  const data = mkdtempSync(path.join(tmpdir(), 'project-test-'));
  t.after(() => rmSync(data, { recursive: true, force: true }));
  const hires: { id: string; desk: string; prompt: string; provider: string; model?: string; owner?: string; git: boolean }[] = [];
  const workers = {
    get: (id: string) => hires.find((w) => w.id === id),
    fetchBase: () => Promise.resolve(),
    deskOccupied: (desk: string) => desk === 'desk-1' || hires.some((h) => h.desk === desk),
    spawn(desk: string, by: string, prompt: string, git: boolean, _kind: string, provider: string, model?: string, _effort?: string, _meeting?: unknown, owner?: string) {
      assert.equal(by, 'Yo');
      const id = String(hires.length + 1);
      hires.push({ id, desk, prompt, git, provider, model, owner });
      return { id, name: 'Worker ' + id, worktree: git ? { branch: 'topic-' + id } : undefined } as WorkerInfo;
    },
  };
  const floor = { id: 'app', def: { data }, project: { branch: 'main', agentProviders: providers }, workers, plan: { wing: 0 } } as unknown as Floor;
  let capacity = 10;
  const errors: string[] = [];
  const ctx = {
    floorOf: () => floor, floors: new Map([[floor.id, floor]]), machine: { room: () => capacity - hires.length },
    accounts: { get: (id: string) => id === 'owner', sharedPassword: true },
    ledger: {} as { hiringPaused?: string }, toastFloor() {}, toFloor() {},
    sendTo(_c: Client, msg: { error: string }) { errors.push(msg.error); },
    warn(_c: Client, reason: string) { errors.push(reason); },
    claudeFor: (p: string) => p === 'claude' ? 'claude' : undefined,
    withSignIn(_c: Client, _signIn: string, go: () => void) { go(); },
  };
  const project = projectFor(ctx as unknown as Ctx, floor);
  project.installed = () => providers;
  return { project, hires, floor, ctx, errors, room(n: number) { capacity = n; } };
}

const settle = () => new Promise<void>((resolve) => setImmediate(resolve));

test('a swarm waits for its plan, dispatches separate branches and joins all reports once', async (t) => {
  const { project, hires } = fixture(t);
  const req = request();
  Object.assign(req.roles[2], { provider: 'opencode', model: 'github-copilot/gemini-4-neon' });
  assert.equal(project.start(req, 'Yo', 'owner'), undefined);
  assert.ok(project.start(request(), 'Yo'));
  await settle();
  assert.equal(hires.length, 1);
  assert.match(hires[0].prompt, /without editing/);
  assert.match(hires[0].prompt, /office-project/);
  assert.ok(project.report('other', 'not mine'));
  assert.ok(project.report('1', ' '.repeat(30)));
  assert.equal(project.report('1', 'Split by API and UI'), undefined);
  assert.ok(project.report('1', 'replay'));
  await settle();
  assert.equal(hires.length, 3);
  assert.equal(hires[2].model, 'github-copilot/gemini-4-neon');
  assert.match(hires[2].prompt, /Split by API and UI/);
  project.report('3', 'UI commit bbb');
  await settle();
  assert.equal(hires.length, 3);
  project.report('2', 'API commit aaa');
  await settle();
  assert.equal(hires.length, 4);
  assert.ok(hires.every((h) => h.owner === 'owner' && h.git && h.desk !== 'desk-1'));
  assert.equal(new Set(hires.map((h) => h.desk)).size, 4);
  assert.match(hires[3].prompt, /topic-2.*API commit aaa.*topic-3.*UI commit bbb/s);
  project.report('4', 'Integrated and verified.');
  assert.equal(project.run?.status, 'done');
  assert.ok(project.report('4', 'again'));
});

test('capacity and budget are checked up front and again at handoff, retry skips occupied seats', async (t) => {
  const { project, hires, ctx, room, floor } = fixture(t);
  room(2);
  assert.ok(project.start(request('team'), 'Yo'));
  room(4);
  ctx.ledger.hiringPaused = 'budget';
  assert.equal(project.start(request(), 'Yo'), 'budget');
  assert.equal(hires.length, 0);
  ctx.ledger.hiringPaused = undefined;
  project.start(request(), 'Yo');
  await settle();
  const spawn = floor.workers.spawn;
  floor.workers.spawn = (...args) => hires.length === 2 ? 'could not create worktree' : spawn(...args);
  project.report('1', 'Two parts');
  await settle();
  assert.equal(hires.length, 2);
  assert.match(project.run?.error ?? '', /worktree/);
  floor.workers.spawn = spawn;
  ctx.ledger.hiringPaused = 'budget';
  await project.advance();
  assert.equal(project.run?.error, 'budget');
  ctx.ledger.hiringPaused = undefined;
  await Promise.all([project.advance(), project.advance()]);
  assert.deepEqual(hires.map((h) => h.provider), ['claude', 'codex', 'gemini']);
});

test('a stop or a closed floor during fetch cancels future hires', async (t) => {
  const { project, hires, ctx } = fixture(t);
  project.start(request(), 'Yo');
  project.stop();
  await settle();
  assert.equal(hires.length, 0);
  project.start(request(), 'Yo');
  await settle();
  project.report('1', 'Go');
  ctx.floors.clear();
  await settle();
  assert.equal(hires.length, 1);
});

test('only an owner or admin can intervene and a report is scoped to the current floor and run', async (t) => {
  const { ctx, floor, errors, hires, project } = fixture(t);
  const owner = { accountId: 'owner', peer: { name: 'Yo' } } as Client;
  const other = { accountId: 'someone-else' } as Client;
  const office = ctx as unknown as Ctx;
  const start = { t: 'project.start', floor: floor.id, request: request('team') } as const;
  projectHandlers['project.start'](office, owner, { ...start, floor: 'elsewhere' });
  assert.equal(project.run, undefined);
  projectHandlers['project.start'](office, owner, start);
  await settle();
  const id = project.run!.id;
  const msg = { t: 'project.report', floor: floor.id, id, worker: '1', report: 'Make an API' } as const;
  projectHandlers['project.report'](office, other, msg);
  projectHandlers['project.report'](office, owner, { ...msg, id: 'old' });
  assert.equal(errors.length, 3);
  assert.equal(hires.length, 1);
  projectHandlers['project.report'](office, owner, msg);
  await settle();
  assert.equal(hires.length, 2);
  projectHandlers['project.stop'](office, owner, { t: 'project.stop', floor: floor.id, id });
  assert.ok(project.report('2', 'Too late'));
  await settle();
  assert.equal(hires.length, 2);
});

test('solo works in a folder without Git and sends no additional hires', async (t) => {
  const { project, floor, hires } = fixture(t);
  floor.project.branch = undefined;
  project.start(request('solo'), 'Yo');
  await settle();
  assert.equal(hires[0].git, false);
  assert.match(hires[0].prompt, /do the work yourself/);
  project.report('1', 'Complete');
  assert.equal(project.run?.status, 'done');
  assert.equal(hires.length, 1);
});

test('Gemini and Copilot via OpenCode use interactive prompts, preserving the exact model id', (t) => {
  assert.equal(configuredProvider('/bin/gemini'), 'gemini');
  const prompt = 'ทำปฏิทินจองห้อง';
  const input = { args: [], h: { info: { model: 'gemini-4-neon' }, state: {} }, prompt };
  assert.deepEqual(gemini.launch(input as any).args, ['--model', 'gemini-4-neon', '--prompt-interactive', prompt]);
  if (process.platform === 'win32') return;
  const dir = mkdtempSync(path.join(tmpdir(), 'project-cli-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const executable = path.join(dir, 'opencode');
  writeFileSync(executable, '#!/bin/sh\necho "opencode v2.4.4"\n', { mode: 0o700 });
  const model = 'github-copilot/gemini-4-neon';
  input.h.info.model = model;
  const launch = opencode.launch({ ...input, args: ['--model', 'vendor/old'], executable, setup: { plugin: 'a' } } as any);
  assert.deepEqual(launch.args, ['mini', '--standalone', '--model', model, '--prompt', prompt]);
});

test('an office restart keeps the plan and ownership without launching the builders twice', async (t) => {
  const { project, hires, ctx, floor } = fixture(t);
  project.start(request('team'), 'Yo', 'owner');
  await settle();
  project.report('1', 'Define the API');
  await settle();
  const next = { ...floor } as Floor;
  ctx.floors.set(next.id, next);
  const restored = projectFor(ctx as unknown as Ctx, next);
  restored.installed = () => providers;
  assert.ok(restored.manages('owner'));
  assert.equal(restored.run?.roles[0].report, 'Define the API');
  assert.equal(hires.length, 2);
  assert.ok(restored.report('1', 'Replay'));
  restored.report('2', 'Ready for review');
  await settle();
  assert.equal(hires.length, 3);
  assert.match(hires[2].prompt, /Define the API.*Ready for review/s);
});
