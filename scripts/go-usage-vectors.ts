// Writes internal/usage/testdata/node.json: how the Node office reads a worker's usage off its
// session's transcripts (src/server/usage.ts), prices it, picks up the hooks the session ran
// (hookFromTranscript) and reads Codex's token counts (src/server/codex-usage.ts), for the Go
// office's internal/usage. Run again only if the Node side changes:
//   node --import tsx scripts/go-usage-vectors.ts
import { appendFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { codexTokenUsage } from '../src/server/codex-usage.js';
import { hookFromTranscript } from '../src/server/workers/inside.js';
import { newTracker, priceOf, restoreTracker, scanTracker, trackerUsage, usageOfMessage } from '../src/server/usage.js';
import type { WorkerInfo } from '../src/shared/protocol.js';

const models = ['claude-fable-5-1', 'claude-mythos-5-2', 'claude-opus-5-5', 'claude-opus-5', 'claude-opus-4-8', 'claude-opus-4-1', 'claude-sonnet-5-5', 'Claude-Sonnet-4-5', 'claude-haiku-4-5', 'claude-3-5-haiku', 'claude-haiku-3-5', 'claude-3-haiku', 'gpt-5.5', ''];
const messages: [string, unknown][] = [
  ['claude-opus-5-5', { input_tokens: 10, output_tokens: 200, cache_creation_input_tokens: 3000, cache_read_input_tokens: 40000 }],
  ['claude-sonnet-5-5', { input_tokens: 7, output_tokens: 3, cache_creation_input_tokens: 1000, cache_creation: { ephemeral_1h_input_tokens: 400 }, cache_read_input_tokens: 5, server_tool_use: { web_search_requests: 2 } }],
  ['claude-haiku-4-5', { input_tokens: -5, output_tokens: 'x', cache_creation_input_tokens: 100, cache_creation: { ephemeral_1h_input_tokens: 900 } }],
  ['x', null],
];

// A session: its transcript grows a step at a time, with a subagent's beside it.
const T = (s: number) => new Date(Date.UTC(2026, 11, 16, 10, 0, s)).toISOString();
const asst = (id: string, model: string, usage: unknown, s: number, extra: Record<string, unknown> = {}) => JSON.stringify({ type: 'assistant', timestamp: T(s), message: { id, model, usage, content: [] }, ...extra });
const steps: { file: 'main' | 'sub' | 'other'; text: string; truncate?: boolean }[] = [
  { file: 'main', text: JSON.stringify({ type: 'user', timestamp: T(1), message: { content: 'hi' } }) + '\n' },
  { file: 'main', text: asst('m1', 'claude-opus-5-5', { input_tokens: 10, output_tokens: 20, cache_read_input_tokens: 1000 }, 2) + '\n' },
  // The same message again, one block later: only what changed counts.
  { file: 'main', text: asst('m1', 'claude-opus-5-5', { input_tokens: 10, output_tokens: 50, cache_read_input_tokens: 1000 }, 3) + '\n' },
  { file: 'main', text: 'not json\n' + asst('m2', '<synthetic>', { input_tokens: 0, output_tokens: 0 }, 4) + '\n' },
  // Half a line: it waits for the rest.
  { file: 'main', text: asst('m3', 'claude-sonnet-5-5', { input_tokens: 1, output_tokens: 2 }, 5).slice(0, 30) },
  { file: 'main', text: asst('m3', 'claude-sonnet-5-5', { input_tokens: 1, output_tokens: 2 }, 5).slice(30) + '\n' },
  { file: 'sub', text: asst('s1', 'claude-haiku-4-5', { input_tokens: 100, output_tokens: 10 }, 6, { isSidechain: true }) + '\n' },
  { file: 'main', text: JSON.stringify({ type: 'attachment', timestamp: T(7), attachment: { type: 'hook_success', hookName: 'PostToolUse:Edit', command: '/home/me/.claude/hooks/format.sh' } }) + '\n' },
  { file: 'main', text: JSON.stringify({ type: 'attachment', timestamp: T(8), attachment: { type: 'hook_error_blocking', hookName: 'Stop', command: 'command hook', pluginId: 'lint@market' } }) + '\n' },
  { file: 'main', text: JSON.stringify({ type: 'attachment', timestamp: T(8), attachment: { type: 'hook_success', hookName: 'Stop', command: 'curl $AGENT_OFFICE_HOOK_URL' } }) + '\n' },
  // Claude Code's own tally at the end of the session.
  { file: 'main', text: JSON.stringify({ type: 'cost-state', timestamp: T(9), totalCostUSD: 0.5, modelUsage: { a: { inputTokens: 11, outputTokens: 60, cacheCreationInputTokens: 5, cacheReadInputTokens: 1000 }, b: { inputTokens: 100, outputTokens: 10 }, c: null } }) + '\n' },
  // Logged before the tally: already in it. After: on top again.
  { file: 'sub', text: asst('s2', 'claude-haiku-4-5', { input_tokens: 5, output_tokens: 5 }, 8, { isSidechain: true }) + '\n' },
  { file: 'main', text: asst('m4', 'claude-opus-5-5', { input_tokens: 3, output_tokens: 4 }, 12) + '\n' },
  { file: 'main', text: JSON.stringify({ type: 'cost-state', totalCostUSD: 1, modelUsage: {}, hasUnknownModelCost: true }) + '\n' },
  // Rewritten shorter: not the file it knew, so it starts over.
  { file: 'other', text: '', truncate: true },
  { file: 'main', text: asst('m5', 'claude-opus-5-5', { input_tokens: 1, output_tokens: 1 }, 13) + '\n' },
];

const dir = mkdtempSync(path.join(tmpdir(), 'usage-vectors-'));
const main = path.join(dir, 'sess.jsonl');
const sub = path.join(dir, 'sess', 'subagents', 'agent-a.jsonl');
mkdirSync(path.dirname(sub), { recursive: true });
writeFileSync(main, '');
const rel = (o: unknown) => JSON.parse(JSON.stringify(o).replaceAll(dir, '<dir>'));
const tracker = newTracker();
tracker.transcript = main;
const info = { feed: [] } as unknown as WorkerInfo;
const scans = steps.map((s) => {
  if (s.truncate) writeFileSync(main, '');
  else appendFileSync(s.file === 'sub' ? sub : main, s.text);
  const changed = scanTracker(tracker, info);
  const feed = (info.feed ?? []).map(({ text, kind, ok, at }) => ({ text, kind, ok, at }));
  return { file: s.file, text: s.text, truncate: !!s.truncate, changed, tracker: rel(tracker), usage: trackerUsage(tracker), feed };
});
rmSync(dir, { recursive: true, force: true });

const restores = [null, 3, {}, { transcript: '/t.jsonl', files: { '/t.jsonl': { offset: 12, lastId: 'm', lastUsage: { input: 1, output: 'x' } }, bad: null }, base: { input: 1, cost: 2, at: 5 }, since: { calls: 2 }, at: 9, model: 'claude-opus-5-5' }, { model: '<synthetic>', at: -1, since: 'x' }];

const hooks = [
  { type: 'attachment', attachment: { type: 'hook_success', hookName: 'PreToolUse:Bash', command: 'C:\\hooks\\check.cmd' }, timestamp: 'nope' },
  { type: 'attachment', attachment: { type: 'async_hook_response', hookName: 'PostToolUse', command: '', exitCode: 2, pluginId: 'p@x' } },
  { type: 'attachment', attachment: { type: 'async_hook_response', hookName: 'PostToolUse', command: 'x/y' } },
  { type: 'attachment', attachment: { type: 'hook_cancelled', hookName: 'Stop' } },
  { type: 'attachment', attachment: { type: 'stopped_by_hook', hookName: 'Stop' } },
  { type: 'attachment', attachment: { type: 'hook_stopped_continuation', hookName: 'Stop' } },
  { type: 'attachment', attachment: { type: 'hook_success', hookName: 3 } },
  { type: 'user' },
];

const codex = [
  { input_tokens: 100, output_tokens: 50, cached_input_tokens: 40, reasoning_output_tokens: 10, total_tokens: 150 },
  { input_tokens: 100, output_tokens: 50, cached_input_tokens: 40, reasoning_output_tokens: 10, total_tokens: 170, cache_write_input_tokens: 5 },
  { input_tokens: 10, output_tokens: 5, cached_input_tokens: 40, reasoning_output_tokens: 0, total_tokens: 15 },
  { input_tokens: 10, output_tokens: 5, cached_input_tokens: 0, reasoning_output_tokens: 0, total_tokens: 15.5 },
  { input_tokens: 10, output_tokens: 5, cached_input_tokens: 0, reasoning_output_tokens: 0 },
  null,
];

const out = {
  prices: models.map((model) => ({ model, price: priceOf(model) })),
  messages: messages.map(([model, usage]) => ({ model, usage, result: usageOfMessage(model, usage) })),
  scans,
  restores: restores.map((saved) => ({ saved, tracker: restoreTracker(saved), usage: trackerUsage(restoreTracker(saved)) })),
  hooks: hooks.map((line) => ({ line, hook: hookFromTranscript(line) ?? null })),
  codex: codex.map((value) => ({ value, usage: codexTokenUsage(value) ?? null })),
};
const outDir = path.join('internal', 'usage', 'testdata');
mkdirSync(outDir, { recursive: true });
writeFileSync(path.join(outDir, 'node.json'), JSON.stringify(out, null, 1) + '\n');
console.log(`wrote ${outDir}/node.json`);
