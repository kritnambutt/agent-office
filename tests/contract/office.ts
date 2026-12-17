// Starts an office for the contract tests: dist/go/agent-office, or the binary CONTRACT_OFFICE names,
// on a throwaway home with two floors (git checkouts) and a fake agent, so a run
// needs no network, no GitHub and no real agent CLI.
import { spawn } from 'node:child_process';
import { execFileSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { AGENT_PROVIDERS, PROVIDER_META } from '../../src/shared/providers.js';

const root = path.join(import.meta.dirname, '..', '..');

export const OFFLINE_GH = 'offline contract board';
export const PASSWORD = 'contract-password';

export interface Office {
  /** http://127.0.0.1:<port> */
  base: string;
  port: number;
  /** The throwaway home everything lives in: normalized to <home> in the recordings. */
  home: string;
  /** Which office this is: the binary's path. */
  target: string;
  /** What the office printed so far. */
  output(): string;
  stop(): Promise<void>;
}

/** The office under test: dist/go/agent-office (make build), or the binary CONTRACT_OFFICE names. */
export function target(): string {
  const t = process.env.CONTRACT_OFFICE || 'go';
  return t === 'go' ? path.join(root, 'dist', 'go', 'agent-office') : t;
}

function command(t: string, args: string[]): [string, string[]] {
  return [t, args];
}

async function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const s = createServer();
    s.on('error', reject);
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address() as { port: number };
      s.close(() => resolve(port));
    });
  });
}

const git = (dir: string, ...args: string[]) => execFileSync('git', ['-C', dir, '-c', 'user.name=Contract', '-c', 'user.email=contract@example.com', ...args], { stdio: 'ignore' });

/** A home with an office folder whose building has two floors, alpha and beta, a checkout that's no floor yet (code/gamma), and a fake agent. */
function makeHome(): { home: string; office: string; agent: string } {
  const home = mkdtempSync(path.join(tmpdir(), 'ao-contract-'));
  const office = path.join(home, 'office');
  mkdirSync(path.join(office, '.agent-office'), { recursive: true });
  const floors = ['alpha', 'beta'].map((name, i) => {
    const dir = path.join(home, 'projects', name);
    mkdirSync(dir, { recursive: true });
    execFileSync('git', ['init', '-q', '-b', 'main', dir]);
    git(dir, 'commit', '-q', '--allow-empty', '-m', 'First');
    // Something on beta's bookshelf (the docs scenario).
    if (name === 'beta') {
      mkdirSync(path.join(dir, 'docs'), { recursive: true });
      writeFileSync(path.join(dir, 'README.md'), '# Beta\n\nSee [the guide](docs/guide.md).\n');
      writeFileSync(path.join(dir, 'docs', 'guide.md'), '---\ntitle: The guide\n---\nText.\n');
      writeFileSync(path.join(dir, 'docs', 'dot.png'), Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64'));
      git(dir, 'add', '.');
      git(dir, 'commit', '-q', '-m', 'Docs');
    }
    return { id: name, name, dir, palette: i, addedBy: 'contract', addedAt: 1700000000000 };
  });
  writeFileSync(path.join(office, '.agent-office', 'floors.json'), JSON.stringify(floors, null, 2));
  // A checkout that isn't a floor yet, for adding one (the building scenario).
  const gamma = path.join(home, 'code', 'gamma');
  mkdirSync(gamma, { recursive: true });
  execFileSync('git', ['init', '-q', '-b', 'main', gamma]);
  git(gamma, 'commit', '-q', '--allow-empty', '-m', 'First');
  // Who the office commits as from the Changes window, the same on any machine.
  writeFileSync(path.join(home, '.gitconfig'), '[user]\n\tname = Contract\n\temail = contract@example.com\n');
  // The agent a hired worker runs, as `claude` so it's the Claude provider: says it's ready, then
  // waits for input like an agent would. A line typed as `hook <event> <payload>` it posts to its
  // provider's hook route, as its hooks would (the hooks scenario), and one typed as `ow <args>` it runs
  // as `office-workers <args>`, the command the office puts on every worker's PATH (office-workers), and one
  // typed as `sh <command>` it runs in its checkout (changes). Asked to name a task (-p, see
  // internal/workers), it answers at once with a fixed name. Every other agent CLI gets the same
  // stand-in, ahead of any real one on PATH, so nothing a run does can reach a real agent.
  const bin = path.join(home, 'bin');
  mkdirSync(bin, { recursive: true });
  // Keep background board refreshes offline too. A real gh may finish its auth
  // check after the first player joins and inject errors into unrelated scenarios.
  writeFileSync(path.join(bin, 'gh'), `#!/bin/sh\necho '${OFFLINE_GH}' >&2\nexit 1\n`, { mode: 0o755 });
  const fake = `#!/bin/sh
if [ "$1" = "-p" ]; then
  cat >/dev/null
  printf '%s\\n' '{"structured_output":{"name":"Greeter","summary":"Saying hello"}}'
  exit 0
fi
printf 'fake agent ready\\r\\n> '
while IFS= read -r line; do
  case "$line" in
    "hook "*)
      rest=\${line#hook }
      curl -s -o /dev/null -X POST -H "Authorization: Bearer $AGENT_OFFICE_HOOK_TOKEN" --data-binary "\${rest#* }" "$AGENT_OFFICE_HOOK_URL/hooks/claude?worker=$AGENT_OFFICE_WORKER_ID&event=\${rest%% *}"
      ;;
    "ow "*)
      eval "office-workers \${line#ow }" >/dev/null 2>&1
      ;;
    "sh "*)
      eval "\${line#sh }" >/dev/null 2>&1
      ;;
  esac
done
`;
  for (const p of AGENT_PROVIDERS) {
    const name = PROVIDER_META[p].bin;
    if (!name) continue;
    writeFileSync(path.join(bin, name), fake);
    chmodSync(path.join(bin, name), 0o755);
  }
  // DeepSeek Harness talks ACP, not a terminal: its stand-in is the fake ACP agent the DSH tests use.
  const acp = fileURLToPath(new URL('../fakes/fake-acp-agent.mjs', import.meta.url));
  writeFileSync(path.join(bin, 'dsh'), `#!/bin/sh\nexec ${JSON.stringify(process.execPath)} ${JSON.stringify(acp)} "$@"\n`);
  chmodSync(path.join(bin, 'dsh'), 0o755);
  const agent = path.join(bin, 'claude');
  return { home, office, agent };
}

/**
 * Starts an office and waits until it answers. The port is picked free and then let go, so another
 * office started at the same moment can take it first: then it tries again on another.
 */
export async function startOffice(): Promise<Office> {
  for (let tries = 1; ; tries++) {
    try {
      return await startOnce();
    } catch (e) {
      if (tries === 3 || !/already in use/.test(String(e))) throw e;
    }
  }
}

async function startOnce(): Promise<Office> {
  const t = target();
  const { home, office, agent } = makeHome();
  const port = await freePort();
  const [cmd, args] = command(t, ['--home', office, '--port', String(port), '--password', PASSWORD, '--no-open', '--agent', agent, '--weather', 'clear']);
  // HOME is the throwaway one too, so nothing of the machine's own (agent settings, gh logins) leaks
  // in, and the fake agents come first on PATH.
  const env: NodeJS.ProcessEnv = { PATH: [path.dirname(agent), process.env.PATH].join(path.delimiter), HOME: home, TZ: 'UTC', LANG: 'C.UTF-8', CI: '1' };
  const child = spawn(cmd, args, { env, cwd: home, stdio: ['ignore', 'pipe', 'pipe'] });
  let out = '';
  child.stdout.on('data', (d) => (out += d));
  child.stderr.on('data', (d) => (out += d));
  const exited = new Promise<void>((resolve) => child.on('exit', () => resolve()));
  const base = `http://127.0.0.1:${port}`;
  const stop = async () => {
    child.kill('SIGTERM');
    const timer = setTimeout(() => child.kill('SIGKILL'), 5000);
    await exited;
    clearTimeout(timer);
    rmSync(home, { recursive: true, force: true });
  };
  for (let i = 0; i < 300; i++) {
    if (child.exitCode !== null) break;
    try {
      if ((await fetch(`${base}/api/health`)).ok) return { base, port, home, target: t, output: () => out, stop };
    } catch {}
    await new Promise((r) => setTimeout(r, 100));
  }
  await stop();
  throw new Error(`the office (${t}) didn't start:\n${out}`);
}
