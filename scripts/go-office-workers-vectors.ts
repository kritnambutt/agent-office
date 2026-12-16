// Writes internal/officeworkers/testdata/node.json: what bin/office-workers.js (the office-workers
// command and MCP server) makes of command lines, the requests it sends, how it words the office's
// answers, and what its MCP server answers, against a stand-in office. The Go office's own
// `agent-office office-workers` is tested against it. Run again only if the Node side changes:
//   node --import tsx scripts/go-office-workers-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
// @ts-expect-error plain JavaScript, no types
import * as ow from '../bin/office-workers.js';

const env = { AGENT_OFFICE_HOOK_URL: 'http://127.0.0.1:4100/', AGENT_OFFICE_WORKER_ID: 'w-me', AGENT_OFFICE_HOOK_TOKEN: 'tok' };

const argvs: string[][] = [
  [],
  ['help'],
  ['list', '--help'],
  ['mcp'],
  ['mcp', 'x'],
  ['list'],
  ['ls', '--json'],
  ['list', 'x'],
  ['list', '-x'],
  ['home'],
  ['home', 'Mochi', 'w-2'],
  ['send-home', '--merged', '--cleanup=keep'],
  ['home', 'Mochi', '--merged'],
  ['home', 'Mochi', '--cleanup', 'nope'],
  ['home', 'Mochi', '--cleanup'],
  ['home', '--merged=yes'],
  ['home', 'Mochi', '--json'],
  ['tell', 'Mochi'],
  ['tell', 'Mochi', '--prompt', 'go on'],
  ['tell'],
  ['tell', 'a', 'b'],
  ['pr', '12'],
  ['link-pr', 'https://github.com/a/b/pull/3', '--worker', ' Mochi '],
  ['pr', '--none'],
  ['pr', '--none', '4'],
  ['pr'],
  ['pr', '12', '--json'],
  ['hire'],
  ['hire', '--prompt=Fix it', '--provider', ' codex ', '--model', 'gpt-5.5', '--effort', 'high', '--desk', 'desk-3', '--issue', '#12', '--no-worktree', '--json'],
  ['hire', '--effort', 'huge'],
  ['hire', '--issue', 'x'],
  ['hire', '--issue', '0'],
  ['hire', 'words'],
  ['hire', '--no-worktree=1'],
  ['nope'],
];

function attempt(f: () => unknown): unknown {
  try {
    return { ok: f() };
  } catch (e) {
    return { error: (e as Error).message, usage: e instanceof ow.UsageError };
  }
}

const row = (o: Record<string, unknown>) => ({ id: 'w-1', name: 'Mochi', kind: 'agent', provider: 'claude', desk: 'Desk 1', status: 'working', hiredBy: 'ada', hiredAt: '2023-11-14T22:13:20.000Z', merged: false, ...o });
const rows = [
  row({}),
  row({ you: true, board: 'PR agent', meeting: true, task: 'Fix: the login', worktree: { path: '.agent-office/worktrees/x', branch: 'office/x' }, pr: { number: 12, state: 'open', title: 'Fix login' }, viewers: ['ada', 'bo'] }),
  row({ kind: 'shell', provider: undefined, worktree: { path: 'p', branch: 'b', deleted: true }, repos: [{ name: 'beta', branch: 'b' }], pr: { number: 3, state: 'merged' }, merged: true, staying: 'still working' }),
  row({ merged: true, pr: { number: 3, state: 'merged' } }),
  row({ status: 'done', viewers: ['ada'] }),
];
const views = [
  {},
  { floor: { id: 'alpha', name: 'alpha' }, freeDesk: 'desk-2', workers: [] },
  { floor: { id: 'alpha', name: 'alpha', repo: 'a/b' }, freeDesk: null, hiringPaused: 'Over budget', leaveOnMerge: true, workers: rows },
  { floor: { id: 'alpha', name: 'alpha' }, freeDesk: 'desk-1', workers: [rows[0]] },
];
const homes = [
  [{}, false],
  [{ results: [] }, true],
  [{ results: [{ worker: 'Mochi', skipped: 'still working' }, { worker: 'Bo', error: 'No worker' }, { worker: 'Cy', went: true }, { worker: 'Di', went: true, note: 'kept its branch', error: 'git said no' }] }, false],
];
const linked = [{ worker: { name: 'Mochi' } }, { worker: { name: 'Mochi', pr: { number: 4, state: 'open', title: 'T' } } }, { worker: { name: 'Mochi', pr: { number: 4, state: 'merged' }, merged: true } }, { worker: { name: 'Mochi', pr: { number: 4, state: 'merged' }, merged: true, staying: 'a board agent' } }, {}];

/** A stand-in office: canned answers by path, and a log of what it was asked. */
function office(answers: Record<string, { status: number; body: string }>) {
  const log: unknown[] = [];
  const fetch = async (url: string, init: { method: string; headers: Record<string, string>; body?: string }) => {
    const u = new URL(url);
    log.push({ method: init.method, url, headers: init.headers, body: init.body ?? null });
    const a = answers[u.pathname] ?? { status: 404, body: '' };
    return { status: a.status, text: async () => a.body };
  };
  return { log, fetch };
}

const listBody = JSON.stringify({ floor: { id: 'alpha', name: 'alpha', branch: 'main' }, you: 'w-me', leaveOnMerge: false, providers: ['claude', 'codex'], defaultProvider: 'claude', freeDesk: 'desk-2', workers: [row({ task: 'Ünïcode “quotes” <b> &  ' })] });
const mcpOffices: Record<string, Record<string, { status: number; body: string }>> = {
  happy: {
    '/office/workers': { status: 200, body: listBody },
    '/office/workers/home': { status: 200, body: JSON.stringify({ results: [{ worker: 'Mochi', id: 'w-1', went: true }] }) },
    '/office/workers/tell': { status: 200, body: JSON.stringify({ ok: true, worker: row({}) }) },
    '/office/workers/pr': { status: 200, body: JSON.stringify({ ok: true, worker: row({ pr: { number: 4, state: 'open' } }) }) },
  },
  refusing: {
    '/office/workers': { status: 401, body: JSON.stringify({ error: 'Send your own' }) },
    '/office/workers/home': { status: 200, body: JSON.stringify({ results: [{ worker: 'X', error: 'No worker here is called X' }] }) },
    '/office/workers/tell': { status: 400, body: 'not json at all' },
    '/office/workers/pr': { status: 405, body: '' },
  },
};
const hireBody = (o: Record<string, unknown>) => JSON.stringify({ ok: true, worker: row(o) });
const mcpRuns: [string, unknown[]][] = [
  [
    'happy',
    [
      { jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18' } },
      { jsonrpc: '2.0', id: 'a', method: 'initialize', params: { protocolVersion: '1999-01-01' } },
      { jsonrpc: '2.0', method: 'notifications/initialized' },
      { jsonrpc: '2.0', id: 2, method: 'ping' },
      { jsonrpc: '2.0', id: 3, method: 'tools/list' },
      { jsonrpc: '2.0', id: 4, method: 'tools/call', params: { name: 'list_workers', arguments: {} } },
      { jsonrpc: '2.0', id: 5, method: 'tools/call', params: { name: 'send_home', arguments: { workers: ['Mochi'] } } },
      { jsonrpc: '2.0', id: 6, method: 'tools/call', params: { name: 'tell_worker', arguments: { worker: 'Mochi', prompt: 'hi' } } },
      { jsonrpc: '2.0', id: 7, method: 'tools/call', params: { name: 'link_pr', arguments: { pr: 4 } } },
      { jsonrpc: '2.0', id: 8, method: 'tools/call', params: { name: 'nope' } },
      { jsonrpc: '2.0', id: 9, method: 'resources/list' },
      { jsonrpc: '1.0', id: 10, method: 'ping' },
      { id: 11 },
      { jsonrpc: '2.0', id: 12, result: {} },
      'junk',
      null,
      { jsonrpc: '2.0', id: null, method: 'ping' },
    ],
  ],
  [
    'refusing',
    [
      { jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: 'list_workers' } },
      { jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name: 'send_home', arguments: { workers: ['X'] } } },
      { jsonrpc: '2.0', id: 3, method: 'tools/call', params: { name: 'tell_worker', arguments: { worker: 'X', prompt: 'hi' } } },
      { jsonrpc: '2.0', id: 4, method: 'tools/call', params: { name: 'link_pr', arguments: { pr: 4 } } },
      { jsonrpc: '2.0', id: 5, method: 'tools/call', params: { name: 'hire_worker', arguments: { prompt: 'x' } } },
    ],
  ],
];

const out: Record<string, unknown> = {};
out.parse = argvs.map((argv) => ({ argv, result: attempt(() => ow.parseArgs(argv)) }));
out.env = [env, {}, { AGENT_OFFICE_HOOK_URL: 'http://x//', AGENT_OFFICE_WORKER_ID: 'w', AGENT_OFFICE_HOOK_TOKEN: '' }].map((e) => ({ env: e, result: attempt(() => ow.officeEnv(e)) }));
const o = ow.officeEnv(env);
out.requests = (['list', 'hire', 'home', 'tell', 'pr'] as const).map((what) => ({ what, body: what === 'list' ? null : { a: 1 }, request: ow.buildRequest(what, o, what === 'list' ? undefined : { a: 1 }) }));
out.refusals = [
  [401, {}], [401, { error: 'no' }], [404, {}], [404, { error: 'No such worker' }], [405, {}], [400, { error: 'Bad' }], [500, {}], [400, { error: 3 }],
].map(([status, body]) => ({ status, body, text: ow.refusal(status, body) }));
out.rows = rows.map((r) => ({ row: r, text: ow.formatWorker(r) }));
out.views = views.map((v) => ({ view: v, text: ow.formatWorkers(v) }));
out.homes = homes.map(([answer, merged]) => ({ answer, merged, text: ow.formatHome(answer, merged) }));
out.linked = linked.map((a) => ({ answer: a, text: ow.formatLinked(a) }));
out.tools = JSON.stringify(ow.TOOLS);

const mcp: unknown[] = [];
for (const [name, msgs] of mcpRuns) {
  const { log, fetch } = office(mcpOffices[name]);
  const replies: unknown[] = [];
  for (const m of msgs) {
    log.length = 0;
    const reply = await ow.handleMcp(m, { env, fetch });
    replies.push({ msg: m, reply: reply === undefined ? null : JSON.stringify(reply), asked: [...log] });
  }
  mcp.push({ office: name, answers: mcpOffices[name], replies });
}
// Hiring, as the office answers it with a worktree and without.
{
  const runs = [hireBody({ worktree: { path: 'p', branch: 'office/mochi' } }), hireBody({})].map(async (body) => {
    const { log, fetch } = office({ '/office/workers': { status: 200, body } });
    const msg = { jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: 'hire_worker', arguments: { prompt: 'Do it', provider: 'codex' } } };
    const reply = await ow.handleMcp(msg, { env, fetch });
    return { office: 'hire', answers: { '/office/workers': { status: 200, body } }, replies: [{ msg, reply: JSON.stringify(reply), asked: [...log] }] };
  });
  mcp.push(...(await Promise.all(runs)));
}
out.mcp = mcp;

const dir = path.join('internal', 'officeworkers', 'testdata');
mkdirSync(dir, { recursive: true });
writeFileSync(path.join(dir, 'node.json'), JSON.stringify(out, null, 1) + '\n');

// What the Go command says that it takes as it is from the Node one: its usage, its MCP tools and the
// instructions its MCP server gives (internal/officeworkers/node.json, built into the binary).
let usage = '';
await ow.main(['help'], { out: (s: string) => (usage = s), err: () => {} });
const init = (await ow.handleMcp({ jsonrpc: '2.0', id: 1, method: 'initialize', params: {} }, { env, fetch })) as { result: { instructions: string } };
writeFileSync(path.join('internal', 'officeworkers', 'node.json'), JSON.stringify({ usage, instructions: init.result.instructions, tools: ow.TOOLS }, null, 1) + '\n');
console.log(`wrote ${dir}/node.json and internal/officeworkers/node.json`);
