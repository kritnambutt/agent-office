#!/usr/bin/env node
// The quality gate every coding agent working on this repo runs through its hooks: Claude Code
// (.claude/settings.json), Codex (.codex/hooks.json) and Antigravity (.agents/hooks.json). One
// script, so the three agents keep the same rules. See docs/agent-setup.md.
//
//   node scripts/agent-gate.mjs check            what `make check` runs: every check, remembered
//   node scripts/agent-gate.mjs stop <agent>     Stop hook: no "done" while a check fails
//   node scripts/agent-gate.mjs pre-tool <agent> PreToolUse hook: no commit or push of unchecked
//                                                work, no hook skipping, pnpm only
//
// <agent> is claude, codex or agy: each wants its answer in its own shape. A passing run is
// remembered by the hash of the working tree (in the git dir, so worktrees share it), so the
// same files are never checked twice. HIVE_GATE=off turns the hooks off for one session.
import { execFileSync, spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const AGENTS = ['claude', 'codex', 'agy'];
/** After this many "not done yet" answers in a row the agent may stop, and must say what failed. */
const MAX_BLOCKS = 4;
/** How much of a failing check's output goes back to the agent. */
const MAX_REASON = 6000;

const git = (args, opts = {}) =>
  execFileSync('git', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'], ...opts }).trim();
const tryGit = (args, opts) => {
  try {
    return git(args, opts);
  } catch {
    return '';
  }
};

// ── The working tree ──────────────────────────────────────────────────────────────────────────

/** The checkout's top folder, from the hook's cwd. */
function rootOf(cwd) {
  return tryGit(['rev-parse', '--show-toplevel'], { cwd });
}

/** Where passing runs are remembered: the shared git dir, so every worktree sees them. */
function stateDir(root) {
  const common = path.resolve(root, git(['rev-parse', '--git-common-dir'], { cwd: root }));
  const dir = path.join(common, 'hive-deck-gate');
  mkdirSync(dir, { recursive: true });
  return dir;
}

/** The tree id of everything in the working tree that git would see (ignored files left out). */
function treeHash(root) {
  const tmp = mkdtempSync(path.join(tmpdir(), 'hive-gate-'));
  try {
    const index = path.resolve(root, git(['rev-parse', '--git-path', 'index'], { cwd: root }));
    const tmpIndex = path.join(tmp, 'index');
    if (existsSync(index)) copyFileSync(index, tmpIndex); // keeps git's stat cache: fast
    const env = { ...process.env, GIT_INDEX_FILE: tmpIndex };
    git(['add', '-A', '.'], { cwd: root, env });
    return git(['write-tree'], { cwd: root, env });
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }
}

/** The tree the work started from: where HEAD left origin/main, or HEAD when there's no origin. */
function baseTree(root) {
  const base = tryGit(['merge-base', 'HEAD', 'origin/main'], { cwd: root }) || 'HEAD';
  return tryGit(['rev-parse', `${base}^{tree}`], { cwd: root });
}

function changedFiles(root, from, to) {
  if (!from) return ['(no base)'];
  return tryGit(['diff', '--name-only', from, to], { cwd: root }).split('\n').filter(Boolean);
}

/** Lines the change adds, file by file. */
function addedLines(root, from, to) {
  if (!from) return [];
  const diff = tryGit(['diff', '--unified=0', '--no-color', from, to], { cwd: root, maxBuffer: 64 << 20 });
  const out = [];
  let file = '';
  for (const line of diff.split('\n')) {
    if (line.startsWith('+++ ')) file = line.replace(/^\+\+\+ (b\/)?/, '');
    else if (line.startsWith('+') && !line.startsWith('+++')) out.push({ file, text: line.slice(1) });
  }
  return out;
}

// ── The checks ────────────────────────────────────────────────────────────────────────────────

const GO_FILE = /\.go$|^go\.(mod|sum)$|^(cmd|internal|desktop)\//;
const TEST_FILE = /(^|\/)tests\/|\.test\.[cm]?[jt]sx?$|_test\.go$/;

/** What `make check` runs, in its order. Go's checks only when Go's files changed (full: always). */
function stepsFor(files, full) {
  const steps = [
    ['typecheck', ['pnpm', 'run', 'typecheck']],
    ['tests', ['pnpm', 'test']],
    ['build', ['pnpm', 'run', 'build']],
  ];
  if (full || files.some((f) => GO_FILE.test(f))) steps.push(['go checks', ['make', '-s', 'check-go']]);
  return steps;
}

/** Ways to get a red check green without fixing it: a skipped or focused test. */
function cheats(lines) {
  const found = [];
  for (const { file, text } of lines) {
    if (!TEST_FILE.test(file)) continue;
    // At the start of a statement, so a test that merely mentions one (in a string) is fine.
    if (/^\s*(it|test|describe|suite)\.(skip|only|todo)\s*\(/.test(text) || /^\s*t\.(Skip|SkipNow|Skipf)\s*\(/.test(text))
      found.push(`${file}: ${text.trim()}`);
  }
  return found;
}

/** The office's own runtime hook entry, which must never be committed (see internal/providers). */
function officeEntryIn(text) {
  try {
    return Object.hasOwn(JSON.parse(text), 'agent-office');
  } catch {
    return false;
  }
}

/** Runs the checks; prints as it goes when loud. Says what failed, with the tail of its output. */
function runChecks(root, steps, loud) {
  const log = [];
  for (const [name, [cmd, ...args]] of steps) {
    if (loud) process.stderr.write(`\n▶ ${name}: ${cmd} ${args.join(' ')}\n`);
    const r = spawnSync(cmd, args, {
      cwd: root,
      encoding: 'utf8',
      stdio: loud ? 'inherit' : ['ignore', 'pipe', 'pipe'],
      maxBuffer: 256 << 20,
      env: { ...process.env, FORCE_COLOR: '0', NO_COLOR: '1' },
    });
    const output = loud ? '' : `${r.stdout ?? ''}${r.stderr ?? ''}`;
    log.push(`$ ${cmd} ${args.join(' ')}\n${output}`);
    if (r.status !== 0) {
      const why = r.error ? `${r.error.message}\n` : '';
      return { failed: name, tail: why + tail(output), log: log.join('\n') };
    }
  }
  return { failed: '', log: log.join('\n') };
}

function tail(text) {
  const lines = text.trimEnd().split('\n');
  let out;
  const failing = lines.flatMap((l, i) => (/^\s*not ok \d/.test(l) ? [i] : []));
  if (failing.length) {
    // node:test's TAP: each failing test with its error, then the totals.
    const blocks = failing.slice(0, 8).map((i) => {
      let end = i + 1;
      while (end < lines.length && end < i + 40 && !/^\s*\.\.\.$/.test(lines[end])) end++;
      return lines.slice(i, end).join('\n');
    });
    const totals = lines.filter((l) => /^# (tests|pass|fail) /.test(l));
    out = `${blocks.join('\n')}\n${totals.join('\n')}`;
  } else {
    const noise = /^\s*(ok \d|# Subtest|duration_ms|type: 'test'|---$|\.\.\.$)/;
    out = lines.filter((l) => !noise.test(l)).slice(-60).join('\n');
  }
  return out.length > MAX_REASON ? `…${out.slice(-MAX_REASON)}` : out;
}

// ── Remembering ───────────────────────────────────────────────────────────────────────────────

const passFile = (dir, tree) => path.join(dir, `pass-${tree}`);
const passed = (dir, tree) => existsSync(passFile(dir, tree));
function remember(dir, tree, steps) {
  writeFileSync(passFile(dir, tree), JSON.stringify({ at: new Date().toISOString(), steps: steps.map((s) => s[0]) }));
}

function blocksFile(dir, session) {
  return path.join(dir, `blocks-${String(session || 'none').replace(/[^\w.-]/g, '_').slice(0, 80)}`);
}
function countBlock(dir, session) {
  const f = blocksFile(dir, session);
  const n = (Number(existsSync(f) ? readFileSync(f, 'utf8') : 0) || 0) + 1;
  writeFileSync(f, String(n));
  return n;
}
function clearBlocks(dir, session) {
  rmSync(blocksFile(dir, session), { force: true });
}

// ── The gate ──────────────────────────────────────────────────────────────────────────────────

/**
 * Whether the work in root may be called done: { ok, reason }. Nothing changed since origin/main
 * is done; a tree that passed before is done; otherwise the checks run now.
 */
function gate(root, { full = false, loud = false } = {}) {
  const tree = treeHash(root);
  const dir = stateDir(root);
  const base = baseTree(root);
  if (!full && tree === base) return { ok: true, tree, reason: 'nothing changed' };

  const lines = addedLines(root, base, tree);
  const skipped = cheats(lines);
  if (skipped.length)
    return {
      ok: false,
      tree,
      reason:
        'The change skips or focuses tests instead of fixing them. Take these out and make the tests pass; ' +
        'if a test is truly wrong, fix the test and say why in your reply:\n' +
        skipped.slice(0, 20).join('\n'),
    };

  if (!full && passed(dir, tree)) return { ok: true, tree, reason: 'already passed' };

  const steps = stepsFor(changedFiles(root, base, tree), full);
  const result = runChecks(root, steps, loud);
  writeFileSync(path.join(dir, 'last.log'), result.log);
  if (result.failed)
    return {
      ok: false,
      tree,
      reason:
        `${result.failed[0].toUpperCase()}${result.failed.slice(1)} failed, so this work isn't done. Fix the cause (don't skip, delete or ` +
        `weaken tests), then finish again. Full log: ${path.join(dir, 'last.log')}\n\n${result.tail}`,
    };
  // A build that rewrites tracked files would make the hash stale: remember what's there now too.
  remember(dir, tree, steps);
  const after = treeHash(root);
  if (after !== tree) remember(dir, after, steps);
  return { ok: true, tree, reason: 'checks pass' };
}

// ── Talking to each agent ─────────────────────────────────────────────────────────────────────

function readInput() {
  try {
    const text = readFileSync(0, 'utf8');
    return text.trim() ? JSON.parse(text) : {};
  } catch {
    return {};
  }
}

const say = (obj) => process.stdout.write(JSON.stringify(obj));

/** Stop: keep the agent working (with why) or let it finish. */
function answerStop(agent, block, reason) {
  if (!block) {
    if (agent !== 'claude') say({});
    return;
  }
  if (agent === 'agy') say({ decision: 'continue', reason });
  else say({ decision: 'block', reason });
}

/** PreToolUse: deny the call with why, or say nothing (the agent's own permissions stand). */
function answerDeny(agent, reason) {
  if (agent === 'agy') say({ decision: 'deny', reason });
  else say({ hookSpecificOutput: { hookEventName: 'PreToolUse', permissionDecision: 'deny', permissionDecisionReason: reason } });
}

function sessionOf(input) {
  return input.session_id || input.conversationId || input.rootConversationId || '';
}

function cwdOf(input) {
  const c = input.cwd || (Array.isArray(input.workspacePaths) && input.workspacePaths[0]) || process.env.CLAUDE_PROJECT_DIR;
  return c && existsSync(c) ? c : process.cwd();
}

function stopHook(agent) {
  const input = readInput();
  if (process.env.HIVE_GATE === 'off') return answerStop(agent, false);
  const root = rootOf(cwdOf(input));
  if (!root) return answerStop(agent, false);
  const dir = stateDir(root);
  const session = sessionOf(input);
  const result = gate(root);
  if (result.ok) {
    clearBlocks(dir, session);
    return answerStop(agent, false);
  }
  if (countBlock(dir, session) > MAX_BLOCKS) {
    clearBlocks(dir, session);
    // Out of tries: let it stop, but it must not claim the work is done.
    process.stderr.write(`hive-deck gate: still failing after ${MAX_BLOCKS} tries\n${result.reason}\n`);
    return answerStop(agent, false);
  }
  answerStop(
    agent,
    true,
    `${result.reason}\n\n(If you can't fix this, stop and tell the person exactly which check fails and why; ` +
      `never say the work is done while it fails.)`,
  );
}

/** Every shell command in a tool call's input, whatever the agent calls the field. */
function commandsIn(value, out = [], key = '') {
  if (typeof value === 'string') {
    if (/^(command|cmd|commandline|command_line|script)$/i.test(key)) out.push(value);
  } else if (Array.isArray(value)) {
    if (/^(command|cmd|argv)$/i.test(key) && value.every((v) => typeof v === 'string')) out.push(value.join(' '));
    else for (const v of value) commandsIn(v, out, key);
  } else if (value && typeof value === 'object') {
    for (const [k, v] of Object.entries(value)) commandsIn(v, out, k);
  }
  return out;
}

/** Why a shell command must not run here, or '' when it may. */
function refuse(command, root) {
  const c = command.replace(/\s+/g, ' ');
  if (/(^|[\s;&|(])(npm|yarn)\s+(i|install|add|ci|remove|uninstall|update|up|run|test|exec)\b/.test(c) || /(^|[\s;&|(])npx\s/.test(c))
    return 'This repo uses pnpm only (AGENTS.md): use `pnpm add`, `pnpm install`, `pnpm run`, `pnpm exec` or `pnpm dlx` instead of npm, npx or yarn.';
  if (/\bgit\b[^;&|]*\s--no-verify\b/.test(c) || /\bgit\b[^;&|]*\scommit\b[^;&|]*\s-n\b/.test(c))
    return "Don't skip git hooks (--no-verify): fix what they report.";
  if (/\bgit\s+push\b[^;&|]*(\s--force(?!-with-lease)\b|\s-f\b)/.test(c) && /\b(main|master)\b/.test(c))
    return 'Never force-push main.';
  const mainCheckout = root && path.resolve(root, tryGit(['rev-parse', '--git-dir'], { cwd: root })) ===
    path.resolve(root, tryGit(['rev-parse', '--git-common-dir'], { cwd: root }));
  if (mainCheckout && (/\bgit\s+stash\b(?!\s+(list|show)\b)/.test(c) || /\bgit\s+reset\s+--hard\b/.test(c) || /\bgit\s+clean\s+-\w*f/.test(c)))
    return 'The main checkout is shared with other sessions (AGENTS.md): never stash, hard-reset or clean it. Do branch work in a git worktree.';

  const shipping = /\bgit\s+(commit|push)\b/.test(c) || /\bgh\s+pr\s+(create|merge)\b/.test(c);
  if (!shipping || !root || process.env.HIVE_GATE === 'off') return '';
  // The office's own Antigravity hook entry is runtime only.
  const hooksFile = path.join(root, '.agents', 'hooks.json');
  const staged = tryGit(['show', ':.agents/hooks.json'], { cwd: root });
  if (officeEntryIn(staged) || (/\s(-a|--all|-am)\b/.test(c) && existsSync(hooksFile) && officeEntryIn(readFileSync(hooksFile, 'utf8'))))
    return 'The office added its runtime "agent-office" entry to .agents/hooks.json; leave that file out of the commit (`git restore --staged .agents/hooks.json`) and commit the rest by name.';
  const tree = treeHash(root);
  if (tree === baseTree(root) || passed(stateDir(root), tree)) return '';
  return 'These files have not passed the checks yet. Run `make check` (typecheck, tests, build and the Go checks; it remembers a pass), fix anything that fails, then commit or push again.';
}

function preToolHook(agent) {
  const input = readInput();
  if (process.env.HIVE_GATE === 'off') return;
  const call = input.tool_input ?? input.toolCall?.args ?? input.toolCall ?? {};
  const commands = commandsIn(call, [], typeof call === 'string' ? 'command' : '');
  if (!commands.length) return;
  const root = rootOf(cwdOf(input));
  for (const command of commands) {
    const why = refuse(command, root);
    if (why) return answerDeny(agent, why);
  }
}

function checkCommand(argv) {
  const root = rootOf(process.cwd());
  if (!root) {
    console.error('not in a git checkout');
    process.exit(2);
  }
  const result = gate(root, { full: !argv.includes('--changed'), loud: true });
  if (result.ok) {
    console.error(`\n✓ ${result.reason} (tree ${result.tree.slice(0, 12)})`);
    return;
  }
  console.error(`\n✗ ${result.reason}`);
  process.exit(1);
}

// Exported for tests/agent-gate.test.ts.
export { cheats, commandsIn, refuse, stepsFor, officeEntryIn };

const [cmd, agent = 'claude', ...rest] = process.argv.slice(2);
if (import.meta.url === `file://${process.argv[1]}` || process.argv[1]?.endsWith('agent-gate.mjs')) {
  if (cmd === 'stop' && AGENTS.includes(agent)) {
    try {
      stopHook(agent);
    } catch (err) {
      // A broken gate must not trap the agent: let it stop, and say so.
      process.stderr.write(`hive-deck gate error: ${err?.message ?? err}\n`);
      answerStop(agent, false);
    }
  } else if (cmd === 'pre-tool' && AGENTS.includes(agent)) {
    try {
      preToolHook(agent);
    } catch (err) {
      process.stderr.write(`hive-deck gate error: ${err?.message ?? err}\n`);
    }
  } else if (cmd === 'check') {
    checkCommand([agent, ...rest]);
  } else {
    console.error('usage: agent-gate.mjs check [--changed] | stop <claude|codex|agy> | pre-tool <claude|codex|agy>');
    process.exit(2);
  }
}
