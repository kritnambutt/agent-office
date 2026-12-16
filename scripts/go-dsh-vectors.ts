// Writes internal/dsh/testdata/node.json and internal/actions/testdata/node.json: what the Node
// office's DeepSeek Harness renderer draws for a run of ACP updates, its approval cards, the small
// mappings around them, what a whole session against the fake ACP agent (tests/fakes) shows and
// sends, and what src/shared/actions.ts makes of tool calls and commands. The Go office's tests
// check internal/dsh and internal/actions do the same. Run again only if the Node side changes:
//   node --import tsx scripts/go-dsh-vectors.ts
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import {
  DshRenderer,
  DshSession,
  configOptionValues,
  dshArgs,
  dshEffort,
  dshUsage,
  permissionChoice,
  permissionOptions,
  renderPermission,
  resolveConfigValue,
  toolKindAction,
} from '../src/server/dsh.js';
import { commandAction, outputFailed, toolAction } from '../src/shared/actions.js';
import type { AgentEffort, Usage, WorkerAction, WorkerStatus } from '../src/shared/protocol.js';

const ESC = '\x1b';
const msg = (text: string) => ({ sessionUpdate: 'agent_message_chunk', content: { type: 'text', text } });
const thought = (text: string) => ({ sessionUpdate: 'agent_thought_chunk', content: { type: 'text', text } });

type Step = { u: unknown } | { end: 'Worked' | 'Stopped' | 'Failed' } | { detail: string };

/** Runs of updates, each drawn by one renderer. */
const renders: Record<string, Step[]> = {
  prose: [{ u: msg('Hello ') }, { u: msg('world.\nSecond line') }, { u: msg(' ends here.\n') }, { end: 'Worked' }],
  markdown: [
    { u: msg('# Title\n## Sub *heading*\n---\n- item **one**\n  * nested `code`\n+ plus [link](https://example.com/a)\n> quoted _it_\nplain *it* and _under_ and **bold** `x` [l](u)\n') },
    { u: msg('* * *\n   ___\n    ---\n-- -\n#nospace\n####### seven\n') },
    { end: 'Worked' },
  ],
  fence: [{ u: msg('Look:\n```ts\nconst a = 1;\t// tab\n') }, { u: msg('```\nafter\n```\nunclosed') }, { end: 'Worked' }],
  'fence across a tool': [{ u: msg('```\ncode') }, { u: { sessionUpdate: 'tool_call', toolCallId: 'a', name: 'read', rawInput: { path: 'x.ts' } } }, { u: msg('more\n') }, { end: 'Stopped' }],
  thinking: [{ u: thought('weighing') }, { u: thought(' it up\nsecond thought') }, { u: msg('answer') }, { u: thought('again') }, { end: 'Worked' }],
  tools: [
    { u: { sessionUpdate: 'tool_call', toolCallId: 't1', title: 'Run tests', kind: 'execute', status: 'pending', rawInput: { command: 'npm test' } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't2', name: 'bash', rawInput: { description: 'List files', command: 'ls -la' } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't3', name: 'web_search', rawInput: { query: 'go regexp' } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't4', name: 'mystery_tool', kind: 'other', rawInput: { z: 3, b: 'short string', a: 'x'.repeat(200) } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't5', kind: 'search', title: 'Search the web', rawInput: { 10: 'ten', 2: 'two', q: 'q' } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't6' } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't7', name: 'Edit', rawInput: { file_path: '/a/b.go', old: 'x' } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't8', name: 'run_code', rawInput: { code: 'print(1)' } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't9', kind: 'fetch', rawInput: { url: 'https://x.dev' } } },
    { u: { sessionUpdate: 'tool_call', toolCallId: 't10', name: 'grep', kind: 'search', rawInput: { pattern: 'TODO', path: 'src' } } },
    { detail: 't1' },
    { detail: 't2' },
    { detail: 'nope' },
    { u: { sessionUpdate: 'tool_call_update', toolCallId: 't1', status: 'completed', kind: 'execute', rawInput: { command: 'go test ./...' } } },
    { u: { sessionUpdate: 'tool_call_update', toolCallId: 't2', status: 'completed' } },
    { u: { sessionUpdate: 'tool_call_update', toolCallId: 't3', status: 'failed', rawOutput: { message: 'rate\nlimited' } } },
    { u: { sessionUpdate: 'tool_call_update', toolCallId: 't4', status: 'failed', rawOutput: 'plain failure', content: [{ type: 'content', content: { type: 'text', text: Array.from({ length: 12 }, (_, i) => `line ${i}  `).join('\n') + '\n\n  \n' } }] } },
    { u: { sessionUpdate: 'tool_call_update', toolCallId: 'unknown', status: 'failed', content: [{ text: 'boom' }, { nope: 1 }, { content: { text: 'nested' } }] } },
    { u: { sessionUpdate: 'tool_call_update', toolCallId: 't7', status: 'failed' } },
    { u: { sessionUpdate: 'tool_call_update', toolCallId: 't8', status: 'in_progress', title: 'Read', kind: 'read' } },
    { end: 'Worked' },
    { u: { sessionUpdate: 'tool_call', toolCallId: 'only' } },
    { end: 'Failed' },
  ],
  'usage and config': [
    { u: { sessionUpdate: 'usage_update', used: 1234.5, size: 200000, cost: { amount: 0.02, currency: 'USD' } } },
    { u: { sessionUpdate: 'usage_update', used: -3, size: 10.4 } },
    { u: { sessionUpdate: 'usage_update', used: 'x', size: 1 } },
    { u: { sessionUpdate: 'usage_update', used: 5, size: 9, cost: { amount: -1 } } },
    { u: msg('pending text') },
    { u: { sessionUpdate: 'config_option_update', configOptions: [{ id: 'model', currentValue: '["p","m"]' }, { id: 'fast', currentValue: true }, { id: 'off', currentValue: false }, { id: '', currentValue: 'x' }, 'junk', { id: 'long', currentValue: 'v '.repeat(100) }] } },
    { u: { sessionUpdate: 'plan', entries: [] } },
    { u: { sessionUpdate: 'available_commands_update' } },
    { u: 'not an object' },
    { u: null },
    { u: msg('') },
    { u: { sessionUpdate: 'agent_message_chunk', content: { text: 7 } } },
    { end: 'Worked' },
  ],
  'hostile text': [
    { u: msg(`clear ${ESC}[2J${ESC}]0;title${ESC}\\ bell\x07 c1\u009b2J bidi\u202eevil\u2066 ok ${ESC}c ${ESC}(B\n`) },
    { u: msg(`split ${ESC}`) },
    { u: msg('[31mred\r\nnext\rline\n') },
    { u: msg(`[${'[]('.repeat(300)}x\n`) },
    { u: msg('**unclosed and `tick\n_a_b_ *c*d* (x) _y_\n') },
    { end: 'Worked' },
  ],
  'long and wide': [
    { u: msg('y'.repeat(4100)) },
    { u: msg('🙂'.repeat(2100)) },
    { u: msg('é\tok   \n') },
    { u: msg(`[label](${'u'.repeat(2100)}) [ok](https://a.b/c)\n`) },
    { end: 'Worked' },
  ],
};

function renderCase(steps: Step[]) {
  const r = new DshRenderer();
  return steps.map((step) => {
    if ('end' in step) return { text: r.endTurn(step.end) };
    if ('detail' in step) return { text: r.toolDetail(step.detail) ?? '' };
    const out = r.render(step.u);
    return { text: out.text, action: out.action ?? '', failed: !!out.failed, usage: out.usage ?? null };
  });
}

const permissionParams: { params: unknown; remembered?: string }[] = [
  {
    params: {
      toolCall: { toolCallId: 't1', title: 'Run tests', kind: 'execute', rawInput: { command: 'npm test -- --watch=false' } },
      options: [
        { optionId: 'allow-once', name: 'Allow once', kind: 'allow_once' },
        { optionId: 'allow-always', name: 'Always allow', kind: 'allow_always' },
        { optionId: 'reject-once', name: 'Reject', kind: 'reject_once' },
      ],
    },
  },
  { params: { toolCall: { toolCallId: 't1', title: 'Run tests' }, options: [{ optionId: 'allow-always', name: 'Always', kind: 'allow_always' }, { optionId: 'reject-once', name: 'Reject', kind: 'reject_once' }] }, remembered: 'rm -rf build' },
  { params: { toolCall: { name: 'edit', rawInput: { description: 'tidy', path: '/x' } }, options: [{ optionId: 'ok' }, { name: 'no id' }, 'junk', { optionId: 'deny', name: `${ESC}[31mDeny\u202e`, kind: 'deny' }] } },
  { params: { options: Array.from({ length: 25 }, (_, i) => ({ optionId: `o${i}`, name: `Option   ${i}\n`, kind: i % 2 ? 'allow_once' : 'other' })) } },
  { params: { toolCall: { title: 'Same', rawInput: { command: 'Same' } }, options: [] } },
  { params: 'not an object' },
  { params: { toolCall: { title: 'x'.repeat(200), rawInput: { command: `echo ${'y'.repeat(4100)}` } }, options: [{ optionId: 'cancel', name: 'Cancel', kind: 'cancel' }] } },
];
const choiceLines = ['1', '2', '3', '9', '0', '01', 'allow-once', 'ALLOW ONCE', 'reject', ' 2 ', '', ' ', 'x', 'Always allow'];

const permissions = permissionParams.map(({ params, remembered }) => {
  const options = permissionOptions(params);
  return {
    params,
    remembered: remembered ?? '',
    options,
    text: renderPermission(params, options, remembered),
    choices: choiceLines.map((line) => permissionChoice(line, options)?.optionId ?? ''),
  };
});

const kinds: [unknown, unknown, unknown, unknown][] = [
  ['read', undefined, undefined, undefined],
  ['edit', undefined, undefined, undefined],
  ['delete', undefined, undefined, undefined],
  ['move', undefined, undefined, undefined],
  ['fetch', undefined, undefined, undefined],
  ['execute', undefined, undefined, { command: 'pnpm test' }],
  ['execute', undefined, undefined, { command: 'cat a' }],
  ['execute', undefined, undefined, { command: 'git push' }],
  ['execute', undefined, undefined, { cmd: 'npm test' }],
  ['search', 'grep', 'Search code', {}],
  ['search', undefined, 'Search the web', {}],
  ['search', 'web_fetch', undefined, {}],
  ['think', 'Read', undefined, undefined],
  ['', 'Read', undefined, undefined],
  [undefined, 'Bash', undefined, { command: 'go test ./...' }],
  [undefined, undefined, 'WebFetch', undefined],
  [undefined, 7, 'Read', undefined],
  [undefined, null, 'Read', undefined],
  [3, 'Read', undefined, undefined],
];
const toolKinds = kinds.map(([kind, name, title, rawInput]) => ({ kind, name, title, rawInput, action: toolKindAction(kind, name, title, rawInput) ?? '' }));

const usages = [
  { used: 10, size: 100 },
  { used: 10.5, size: 99.5, cost: { amount: 1.25 } },
  { used: 2.5, size: -1, cost: { amount: 'x' } },
  { used: 1 },
  { size: 1 },
  'nope',
  { used: 1e20, size: 1, cost: {} },
].map((update) => ({ update, usage: dshUsage(update) ?? null }));

const modelOption = {
  id: 'model',
  options: [
    { group: 'deepseek', name: 'DeepSeek', options: [{ value: '["deepseek-official","deepseek-v4-pro"]', name: 'V4 Pro' }, { value: '["deepseek-official","deepseek-v4-flash"]' }] },
    { value: 'plain-model', name: 'Plain' },
    { value: '' },
    'junk',
    { value: '[1,2]', name: 'numbers' },
  ],
};
const configs = [
  { option: modelOption, inputs: ['V4 Pro', 'v4 pro', 'deepseek-v4-flash', 'DEEPSEEK-V4-PRO', 'plain-model', ' Plain ', 'unknown', '', '2', '["deepseek-official","deepseek-v4-pro"]'] },
  { option: { id: 'x' }, inputs: [' keep '] },
  { option: { options: [{ value: 'not json' }, { value: '{"a":1}' }, { value: '["only"]' }] }, inputs: ['only', 'not json', ''] },
  { option: 'junk', inputs: ['a'] },
].map(({ option, inputs }) => ({ option, values: configOptionValues(option), resolved: inputs.map((input) => ({ input, value: resolveConfigValue(input, option) })) }));

const efforts = (['low', 'medium', 'high', 'xhigh', 'max', 'other'] as AgentEffort[]).map((e) => ({ effort: e, dsh: dshEffort(e) }));
const args = [
  { profile: 'acp', patches: ['/p.yml'], extra: ['--verbose'], args: dshArgs({ profile: 'acp', patches: ['/p.yml'], extra: ['--verbose'] }) },
  { profile: 'other', patches: [], extra: [], args: dshArgs({ profile: 'other' }) },
];

// ---------------------------------------------------------------------------
// Whole sessions against the fake agent

type Action =
  | { start: string; launch?: { model?: string; effort?: AgentEffort; resume?: string; firstPrompt?: string }; env?: Record<string, string> }
  | { on: string; wait: 'status' | 'output' | 'exit' | 'prompts'; value?: string }
  | { on: string; prompt: string }
  | { on: string; input: string }
  | { on: string; close: true }
  | { sleep: number };

type Recorded = { statuses: WorkerStatus[]; output: string; actions: string[]; usage: Usage[]; sessions: string[]; prompts: string[]; exits: { code: number; error: string; quiet: boolean }[] };

const scenarios: Record<string, Action[]> = {
  'model and effort': [{ start: 'a', launch: { model: 'Fake Pro', effort: 'xhigh' } }, { on: 'a', wait: 'status', value: 'idle' }],
  'stale model': [{ start: 'a', launch: { model: 'no-such-model' } }, { on: 'a', wait: 'status', value: 'idle' }],
  'prompt and approve with a number': [
    { start: 'a' },
    { on: 'a', wait: 'status', value: 'idle' },
    { on: 'a', prompt: 'run the tests' },
    { on: 'a', wait: 'status', value: 'needs_input' },
    { on: 'a', input: '1\r' },
    { on: 'a', wait: 'status', value: 'done' },
  ],
  'Escape cancels a turn': [
    { start: 'a', env: { DSH_FAKE_NO_SETTLE: '1' } },
    { on: 'a', wait: 'status', value: 'idle' },
    { on: 'a', prompt: 'something long' },
    { on: 'a', wait: 'output', value: 'npm test' },
    { on: 'a', prompt: 'second' },
    { on: 'a', input: '\x1b' },
    { on: 'a', wait: 'status', value: 'done' },
  ],
  'Escape rejects, Enter allows once': [
    { start: 'a' },
    { on: 'a', wait: 'status', value: 'idle' },
    { on: 'a', prompt: 'run the tests' },
    { on: 'a', wait: 'status', value: 'needs_input' },
    { on: 'a', input: '\x1b' },
    { on: 'a', wait: 'status', value: 'done' },
    { on: 'a', prompt: 'again' },
    { on: 'a', wait: 'output', value: 'Waiting for approval' },
    { sleep: 100 },
    { on: 'a', input: '\r' },
    { on: 'a', wait: 'output', value: 'Worked' },
  ],
  'always only': [
    { start: 'a', env: { DSH_FAKE_ALWAYS_ONLY: '1' } },
    { on: 'a', wait: 'status', value: 'idle' },
    { on: 'a', prompt: 'run the tests' },
    { on: 'a', wait: 'status', value: 'needs_input' },
    { on: 'a', input: '\r' },
    { on: 'a', wait: 'output', value: 'no allow-once choice here' },
    { on: 'a', input: 'some pasted text\r\r\r' },
    { on: 'a', wait: 'output', value: 'Enter allows once, Esc rejects, or type a listed number' },
    { on: 'a', input: 'Always allow' },
    { on: 'a', input: '\r' },
    { on: 'a', wait: 'status', value: 'done' },
  ],
  'no reject choice': [
    { start: 'a', env: { DSH_FAKE_NO_REJECT: '1' } },
    { on: 'a', wait: 'status', value: 'idle' },
    { on: 'a', prompt: 'run the tests' },
    { on: 'a', wait: 'status', value: 'needs_input' },
    { on: 'a', input: '\x1b' },
    { on: 'a', wait: 'status', value: 'done' },
  ],
  'typing and echo': [
    { start: 'a', env: { DSH_FAKE_NO_PERMISSION: '1', DSH_FAKE_NO_COST: '1' } },
    { on: 'a', wait: 'status', value: 'idle' },
    { on: 'a', prompt: `fix ${ESC}]0;owned\x07it\nand \u009b2Jthis` },
    { on: 'a', wait: 'status', value: 'done' },
    { on: 'a', input: 'a' },
    { on: 'a', input: '\u009b' },
    { on: 'a', input: 'b\u202ec' },
    { on: 'a', input: `${ESC}[A${ESC}OPfix 🙂x\x7f\x7f` },
    { on: 'a', input: '\x03' },
    { on: 'a', input: 'fix the' },
    { on: 'a', input: ' login\r' },
    { on: 'a', wait: 'prompts', value: 'fix the login' },
    { on: 'a', wait: 'output', value: 'Worked' },
  ],
  'first prompt and resume': [
    { start: 'a', launch: { firstPrompt: 'hello' }, env: { DSH_FAKE_NO_PERMISSION: '1' } },
    { on: 'a', wait: 'status', value: 'done' },
    { on: 'a', close: true },
    { on: 'a', wait: 'exit' },
    { start: 'b', launch: { resume: 'sess-1' } },
    { on: 'b', wait: 'status', value: 'idle' },
    { start: 'c', launch: { resume: 'sess-1' }, env: { DSH_FAKE_RESUME_FAILS: '1' } },
    { on: 'c', wait: 'status', value: 'idle' },
  ],
  'not running': [{ start: 'a', launch: {}, env: { DSH_FAKE_BINARY: 'missing' } }, { on: 'a', wait: 'exit' }],
};

const fake = path.resolve('tests/fakes/fake-acp-agent.mjs');

function recorder() {
  const state: Recorded = { statuses: [], output: '', actions: [], usage: [], sessions: [], prompts: [], exits: [] };
  return {
    state,
    events: {
      output: (text: string) => (state.output += text),
      status: (s: WorkerStatus) => state.statuses.push(s),
      action: (a: WorkerAction | undefined) => state.actions.push(a ?? ''),
      usage: (u: Usage) => state.usage.push(u),
      session: (id: string) => state.sessions.push(id),
      prompted: (text: string) => state.prompts.push(text),
      exit: (code: number | null, error: string | undefined, quiet: boolean) => state.exits.push({ code: code ?? -1, error: error ?? '', quiet }),
    },
  };
}

async function until(check: () => boolean, what: string) {
  const end = Date.now() + 10_000;
  while (!check()) {
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
}

async function play(actions: Action[]) {
  const root = mkdtempSync(path.join(tmpdir(), 'ao-dsh-vectors-'));
  const files = { DSH_FAKE_SESSIONS: path.join(root, 'sessions.txt'), DSH_FAKE_ANSWER: path.join(root, 'answers.jsonl') };
  writeFileSync(files.DSH_FAKE_ANSWER, '');
  const running: Record<string, { session: DshSession; state: Recorded }> = {};
  try {
    for (const a of actions) {
      if ('sleep' in a) await new Promise((resolve) => setTimeout(resolve, a.sleep));
      else if ('start' in a) {
        const { state, events } = recorder();
        const missing = a.env?.DSH_FAKE_BINARY === 'missing';
        const session = new DshSession(
          {
            file: missing ? path.join(root, 'no-such-dsh') : process.execPath,
            args: missing ? [] : [fake],
            cwd: root,
            env: { PATH: process.env.PATH, ...files, ...a.env },
            model: a.launch?.model,
            effort: a.launch?.effort,
            resumeSessionId: a.launch?.resume,
            firstPrompt: a.launch?.firstPrompt,
          },
          events,
        );
        running[a.start] = { session, state };
        session.start();
      } else {
        const { session, state } = running[a.on];
        if ('prompt' in a) session.prompt(a.prompt);
        else if ('input' in a) session.writeInput(a.input);
        else if ('close' in a) session.close();
        else if (a.wait === 'status') await until(() => state.statuses.includes(a.value as WorkerStatus), `${a.on} ${a.value}`);
        else if (a.wait === 'output') await until(() => state.output.includes(a.value ?? ''), `${a.on} "${a.value}"`);
        else if (a.wait === 'prompts') await until(() => state.prompts.includes(a.value ?? ''), `${a.on} prompt "${a.value}"`);
        else await until(() => state.exits.length > 0, `${a.on} exit`);
      }
    }
    // Every session is closed the same way, so the recording ends the same way.
    for (const { session, state } of Object.values(running)) {
      session.close();
      await until(() => state.exits.length > 0, 'exit');
    }
    await new Promise((resolve) => setTimeout(resolve, 50));
    const answers = readFileSync(files.DSH_FAKE_ANSWER, 'utf8').split('\n').filter(Boolean).map((line) => JSON.parse(line) as unknown);
    const states = Object.fromEntries(Object.entries(running).map(([name, { state }]) => [name, { ...state, exits: state.exits.map((e) => ({ ...e, error: e.error.replaceAll(root, '<root>') })) }]));
    return { actions, sessions: states, answers };
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

const sessions: Record<string, unknown> = {};
for (const [name, actions] of Object.entries(scenarios)) sessions[name] = await play(actions);

// ---------------------------------------------------------------------------
// actions.ts

const tools: [unknown, unknown][] = [
  ['Read', undefined], ['Grep', undefined], ['read_file', undefined], ['Edit', undefined], ['apply_patch', undefined], ['WebSearch', undefined],
  ['mcp__fetch__fetch', undefined], ['mcp__github__create_issue', undefined], ['mcp__browser__open_url', undefined], ['TodoWrite', undefined],
  ['exec_command', undefined], ['exec_command', { command: 'pytest -x' }], ['Bash', { command: 'npm test' }], ['Bash', { command: 'git commit -m "wip"' }],
  ['Bash', { command: 7 }], ['functions.shell', { command: 'ls' }], ['server:READ', undefined], ['a/b.c:Edit', undefined], [undefined, undefined], [7, undefined],
];
const commands = [
  'npm test', 'npm run build', 'npm run test:unit -- --watch=false', 'pnpm --silent typecheck', 'yarn lint', 'bun test',
  'cd web && npm run build 2>&1 | tail -20', 'npx vitest run src/foo.test.ts', 'NODE_ENV=test node --import tsx --test tests/*.test.ts',
  './node_modules/.bin/jest --ci', 'python -m pytest -x tests/', 'uv run pytest', 'go test ./...', 'cargo clippy --all-targets',
  'timeout 300 make -j8', './gradlew assemble', 'npx tsc --noEmit', 'cat src/main.ts', 'rg -n "setStatus" src', 'grep -r foo . | head',
  'cd src && ls -la', 'git --no-pager log --oneline -5', 'git -C ../other diff HEAD~1', 'sed -n 1,40p README.md', 'gh pr view 12 --comments',
  'git add -A && git commit -m "Add tests"', 'npm install', 'mkdir -p tests', 'echo "npm test"', 'rm -f build.log', 'git push origin HEAD',
  'cat tests/actions.test.ts', 'sudo env FOO="a b" nice make', '(cd x; vitest)', 'C:\\tools\\jest.cmd --ci', 'JEST.EXE', 'npm run -s e2e:ci',
  'npm --prefix web run lint:fix', 'export A=1 && cat x', 'ls; npm test', 'echo hi; cat x', 'deno check main.ts', 'make', '', '   ', 'pnpm run', 'yarn -s',
];
const outputs = [
  'Tests:       2 failed, 14 passed, 16 total', ' Test Files  1 failed | 3 passed (4)', '# tests 40\n# pass 38\n# fail 2',
  '============ 3 failed, 10 passed in 1.20s ============', '  12 passing (40ms)\n  1 failing', '--- FAIL: TestLogin (0.00s)\nFAIL\tgithub.com/x/y\t0.01s',
  'test result: FAILED. 3 passed; 1 failed', "src/a.ts(3,7): error TS2322: Type 'string' is not assignable to type 'number'.",
  'npm ERR! Test failed.  See above for more details.', 'Tests:       16 passed, 16 total', '# tests 40\n# pass 40\n# fail 0',
  '============ 10 passed in 1.20s ============', '  ✓ reports 3 errors when the input is empty', 'Found 0 errors. Watching for file changes.',
  'ok  \tgithub.com/x/y\t0.01s', 'error[E0308]: mismatched types', 'make: *** [all] Error 2', 'Found 2 errors in 1 file.',
  `FAIL x\n${'filler line\n'.repeat(1000)}`, `${'filler line\n'.repeat(1000)}--- FAIL: TestX`,
];

const actionsOut = {
  tools: tools.map(([tool, input]) => ({ tool, input, action: toolAction(tool, input) ?? '' })),
  commands: commands.map((command) => ({ command, action: commandAction(command) ?? '' })),
  outputs: outputs.map((output) => ({ output, failed: outputFailed(output) })),
};

function save(file: string, data: unknown) {
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, `${JSON.stringify(data, null, 1)}\n`);
  console.log(`wrote ${file}`);
}

save('internal/dsh/testdata/node.json', {
  renders: Object.fromEntries(Object.entries(renders).map(([name, steps]) => [name, { steps, out: renderCase(steps) }])),
  permissions,
  toolKinds,
  usages,
  configs,
  efforts,
  args,
  sessions,
});
save('internal/actions/testdata/node.json', actionsOut);
