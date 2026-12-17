import test from 'node:test';
import assert from 'node:assert/strict';
import { accessSync, appendFileSync, chmodSync, constants, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

type Invocation = {
  kind: string;
  args: string[];
  stdin?: string;
  env: {
    workerId?: string;
    hookToken?: string;
    hookUrl?: string;
    opencodeConfig?: string;
    grokHome?: string;
    grokAuth?: string;
    xdgConfig?: string;
    xdgData?: string;
    xdgState?: string;
    path?: string;
  };
};

type Fixture = {
  root: string;
  data: string;
  log: string;
  claude: string;
  opencode: string;
  codex: string;
  grok: string;
  muse: string;
  cursor: string;
  custom: string;
  read(): Invocation[];
  close(): void;
};

/** Keep provider CLIs in this test fixture from seeing a user's config or credentials. */
function isolateProviderEnvironment(f: Fixture, t: { after(fn: () => void): void }) {
  const previous = {
    PATH: process.env.PATH,
    HOME: process.env.HOME,
    USERPROFILE: process.env.USERPROFILE,
    XDG_CONFIG_HOME: process.env.XDG_CONFIG_HOME,
    XDG_DATA_HOME: process.env.XDG_DATA_HOME,
    XDG_STATE_HOME: process.env.XDG_STATE_HOME,
    XDG_CACHE_HOME: process.env.XDG_CACHE_HOME,
    CLAUDE_CONFIG_DIR: process.env.CLAUDE_CONFIG_DIR,
    OPENCODE_CONFIG_DIR: process.env.OPENCODE_CONFIG_DIR,
    CODEX_HOME: process.env.CODEX_HOME,
    GROK_HOME: process.env.GROK_HOME,
  };
  const home = path.join(f.root, 'home');
  const config = path.join(f.root, 'config');
  const data = path.join(f.root, 'xdg-data');
  const state = path.join(f.root, 'xdg-state');
  const cache = path.join(f.root, 'xdg-cache');
  process.env.PATH = `${path.dirname(f.claude)}${path.delimiter}${previous.PATH ?? ''}`;
  process.env.HOME = home;
  process.env.USERPROFILE = home;
  process.env.XDG_CONFIG_HOME = config;
  process.env.XDG_DATA_HOME = data;
  process.env.XDG_STATE_HOME = state;
  process.env.XDG_CACHE_HOME = cache;
  process.env.CLAUDE_CONFIG_DIR = path.join(config, 'claude');
  process.env.OPENCODE_CONFIG_DIR = path.join(config, 'opencode');
  process.env.CODEX_HOME = path.join(config, 'codex');
  process.env.GROK_HOME = path.join(home, '.grok');
  // Delete by variable name only. Do not read or log any credential value.
  for (const key of Object.keys(process.env)) {
    // These are the office hook variables used by the in-process OpenCode
    // plugin test; they are synthetic protocol values, not provider secrets.
    if (key.startsWith('AGENT_OFFICE_')) continue;
    if (/(?:API_KEY|AUTH_TOKEN|ACCESS_TOKEN|SECRET|PASSWORD|CREDENTIAL|TOKEN)/i.test(key)) delete process.env[key];
  }
  t.after(() => {
    for (const [key, value] of Object.entries(previous)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
  });
}

const fakeAgent = `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const log = process.env.FAKE_AGENT_LOG;
const kind = path.basename(process.argv[1]);
const args = process.argv.slice(2);
if (kind === 'opencode' && args[0] === '--version') { console.log('1.9.0'); process.exit(0); }
const record = (extra = {}) => fs.appendFileSync(log, JSON.stringify({
  kind,
  args,
  ...extra,
  env: {
    workerId: process.env.AGENT_OFFICE_WORKER_ID,
    hookToken: process.env.AGENT_OFFICE_HOOK_TOKEN,
    hookUrl: process.env.AGENT_OFFICE_HOOK_URL,
    opencodeConfig: process.env.OPENCODE_CONFIG_CONTENT,
    grokHome: process.env.GROK_HOME,
    grokAuth: process.env.GROK_AUTH_PATH,
    xdgConfig: process.env.XDG_CONFIG_HOME,
    xdgData: process.env.XDG_DATA_HOME,
    xdgState: process.env.XDG_STATE_HOME,
    path: process.env.PATH,
  },
}) + '\\n');
record();

// The task namer invokes Claude as a non-interactive JSON command. Keep that
// invocation deterministic and separate from the worker's real PTY process.
if (args.includes('--output-format')) {
  process.stdout.write(JSON.stringify({ structured_output: { name: 'Fake Task', summary: 'Recording a deterministic test task' } }));
  process.exit(0);
}

process.stdout.write('fake-agent-ready\\r\\n');
process.stdin.setEncoding('utf8');
process.stdin.on('data', (chunk) => record({ stdin: chunk }));
process.stdin.resume();
const delay = Number(process.env.FAKE_AGENT_EXIT_MS || 0);
if (delay > 0) setTimeout(() => process.exit(0), delay).unref();
`;

function fixture(): Fixture {
  const root = mkdtempSync(path.join(tmpdir(), 'agent-office-workers-'));
  const data = path.join(root, 'data');
  const bin = path.join(root, 'bin');
  const log = path.join(root, 'invocations.jsonl');
  const claude = path.join(bin, 'claude');
  const opencode = path.join(bin, 'opencode');
  const custom = path.join(bin, 'custom-agent');
  const codex = path.join(bin, 'codex');
  const grok = path.join(bin, 'grok');
  const muse = path.join(bin, 'muse');
  const cursor = path.join(bin, 'cursor-agent');
  mkdirSync(data, { recursive: true });
  mkdirSync(bin, { recursive: true });
  writeFileSync(claude, fakeAgent, { mode: 0o700 });
  writeFileSync(opencode, fakeAgent, { mode: 0o700 });
  writeFileSync(custom, fakeAgent, { mode: 0o700 });
  writeFileSync(codex, fakeAgent, { mode: 0o700 });
  writeFileSync(grok, fakeAgent, { mode: 0o700 });
  writeFileSync(muse, fakeAgent, { mode: 0o700 });
  writeFileSync(cursor, fakeAgent, { mode: 0o700 });
  chmodSync(claude, 0o700);
  chmodSync(opencode, 0o700);
  chmodSync(custom, 0o700);
  chmodSync(grok, 0o700);
  chmodSync(muse, 0o700);
  chmodSync(cursor, 0o700);
  writeFileSync(log, '');
  return {
    root,
    data,
    log,
    claude,
    opencode,
    codex,
    grok,
    muse,
    cursor,
    custom,
    read() {
      if (!existsSync(log)) return [];
      return readFileSync(log, 'utf8').split('\n').filter(Boolean).map((line) => JSON.parse(line) as Invocation);
    },
    close() {
      rmSync(root, { recursive: true, force: true });
    },
  };
}

async function waitFor<T>(read: () => T, predicate: (value: T) => boolean, timeout = 4000): Promise<T> {
  const end = Date.now() + timeout;
  let value = read();
  while (!predicate(value) && Date.now() < end) {
    await new Promise((resolve) => setTimeout(resolve, 25));
    value = read();
  }
  assert.ok(predicate(value), 'timed out waiting for fake agent state');
  return value;
}

function hasPrompt(invocation: Invocation, prompt: string): boolean {
  return invocation.args.includes(prompt) || invocation.stdin?.includes(prompt) === true;
}

/** Each Claude worker launch so far (not the task namer's calls), oldest first. */
const launches = (f: Fixture) => f.read().filter((r) => r.kind === 'claude' && r.args.includes('--settings'));
/** What a launch was told to do: the prompt after `--`, if any. */
const promptOf = (r: Invocation) => (r.args.includes('--') ? r.args[r.args.indexOf('--') + 1] : undefined);

function carryOnFixture(t: { after(fn: () => void): void }) {
  const f = fixture();
  isolateProviderEnvironment(f, t);
  const oldLog = process.env.FAKE_AGENT_LOG;
  process.env.FAKE_AGENT_LOG = f.log;
  t.after(() => {
    if (oldLog === undefined) delete process.env.FAKE_AGENT_LOG;
    else process.env.FAKE_AGENT_LOG = oldLog;
    f.close();
  });
  return f;
}
