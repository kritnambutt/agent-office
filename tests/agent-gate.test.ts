// The agents' quality gate (scripts/agent-gate.mjs) and the files that wire it into Claude Code,
// Codex and Antigravity: the same rules for all three, and the same skills in each one's folder.
import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { cheats, commandsIn, officeEntryIn, refuse, stepsFor } from '../scripts/agent-gate.mjs';

const root = path.join(import.meta.dirname, '..');
const read = (p: string) => readFileSync(path.join(root, p), 'utf8');
const SCRIPT = path.join(root, 'scripts', 'agent-gate.mjs');

test('every agent runs the gate on Stop and on shell commands', () => {
  const claude = JSON.parse(read('.claude/settings.json')).hooks;
  const codex = JSON.parse(read('.codex/hooks.json')).hooks;
  const agy = JSON.parse(read('.agents/hooks.json'))['hive-deck-gate'];
  const commands = (groups: any[]) => groups.flatMap((g) => (g.hooks ?? [g]).map((h: any) => h.command as string));
  for (const [agent, hooks, stopName] of [
    ['claude', claude, 'Stop'],
    ['codex', codex, 'Stop'],
    ['agy', agy, 'Stop'],
  ] as const) {
    assert.match(commands(hooks[stopName]).join('\n'), new RegExp(`agent-gate\\.mjs" stop ${agent}$`, 'm'), agent);
    assert.match(commands(hooks.PreToolUse).join('\n'), new RegExp(`agent-gate\\.mjs" pre-tool ${agent}$`, 'm'), agent);
  }
});

test("the gate's Antigravity entry survives the office adding and removing its own", () => {
  // The office rewrites .agents/hooks.json as JSON.stringify(_, null, 2) + newline while its
  // workers run (internal/providers/antigravity.go): the committed file must already be in that
  // shape, so taking the office's entry out leaves no change behind.
  const text = read('.agents/hooks.json');
  assert.equal(text, `${JSON.stringify(JSON.parse(text), null, 2)}\n`);
  assert.ok(!officeEntryIn(text));
  assert.ok(officeEntryIn(JSON.stringify({ 'agent-office': {}, 'hive-deck-gate': {} })));
});

test('the skills are the same for every agent', () => {
  const skills = readdirSync(path.join(root, '.agents/skills')).sort();
  assert.ok(skills.length > 0);
  assert.deepEqual(readdirSync(path.join(root, '.claude/skills')).sort(), skills, 'run: cp -R .agents/skills/. .claude/skills/');
  for (const name of skills) {
    const text = read(`.agents/skills/${name}/SKILL.md`);
    assert.equal(read(`.claude/skills/${name}/SKILL.md`), text, `.claude/skills/${name} is out of date: cp -R .agents/skills/. .claude/skills/`);
    const front = /^---\nname: (.+)\ndescription: (.+)\n---\n/.exec(text);
    assert.ok(front, `${name}: SKILL.md starts with name and description`);
    assert.equal(front[1], name);
  }
});

test('commands are found in every agent’s tool call', () => {
  assert.deepEqual(commandsIn({ command: 'git push' }), ['git push']); // Claude's Bash
  assert.deepEqual(commandsIn({ command: ['bash', '-lc', 'git commit -m x'] }, [], ''), ['bash -lc git commit -m x']); // Codex
  assert.deepEqual(commandsIn({ CommandLine: 'pnpm test', Cwd: '/x' }), ['pnpm test']); // agy run_command
  assert.deepEqual(commandsIn({ file_path: 'a.ts', content: 'git push' }), []);
});

test('refuses npm, skipped hooks, force-pushing main', () => {
  for (const c of ['npm install left-pad', 'cd x && npm i', 'yarn add x', 'npx tsx a.ts', 'npm run build'])
    assert.match(refuse(c, ''), /pnpm/, c);
  assert.match(refuse('git commit --no-verify -m x', ''), /no-verify/);
  assert.match(refuse('git push --force origin main', ''), /force-push/);
  for (const c of ['pnpm add x', 'git push --force-with-lease origin claude/x', 'ls', 'git status', 'echo npm'])
    assert.equal(refuse(c, ''), '', c);
});

test('spots tests skipped or focused to get green', () => {
  const lines = [
    { file: 'tests/a.test.ts', text: "test.skip('x', () => {});" },
    { file: 'tests/b.test.ts', text: "it.only('y', () => {});" },
    { file: 'internal/x/x_test.go', text: '\tt.Skip("flaky")' },
    { file: 'src/client/a.ts', text: 'list.skip(1)' },
    { file: 'tests/c.test.ts', text: "test('fine', () => {});" },
  ];
  assert.deepEqual(
    cheats(lines).map((l: string) => l.split(':')[0]),
    ['tests/a.test.ts', 'tests/b.test.ts', 'internal/x/x_test.go'],
  );
});

test("Go's checks run only when Go changed", () => {
  const names = (files: string[], full = false) => stepsFor(files, full).map((s: [string]) => s[0]);
  assert.deepEqual(names(['src/client/main.ts']), ['typecheck', 'tests', 'build']);
  assert.deepEqual(names(['internal/office/office.go']), ['typecheck', 'tests', 'build', 'go checks']);
  assert.deepEqual(names(['README.md'], true), ['typecheck', 'tests', 'build', 'go checks']);
});

test('a repo with nothing changed may stop; commits of unchecked files are refused', () => {
  const dir = mkdtempSync(path.join(tmpdir(), 'gate-'));
  try {
    const sh = (...args: string[]) => execFileSync('git', args, { cwd: dir, encoding: 'utf8' });
    sh('init', '-q', '-b', 'main');
    sh('-c', 'user.email=t@t', '-c', 'user.name=t', 'commit', '-q', '--allow-empty', '-m', 'init');
    const hook = (kind: string, agent: string, input: object) =>
      execFileSync('node', [SCRIPT, kind, agent], { cwd: dir, input: JSON.stringify({ cwd: dir, ...input }), encoding: 'utf8' });
    // Nothing changed: Claude says nothing, Codex and agy get {}.
    assert.equal(hook('stop', 'claude', { session_id: 's' }), '');
    assert.equal(hook('stop', 'codex', { session_id: 's' }), '{}');
    assert.equal(hook('stop', 'agy', { conversationId: 's' }), '{}');
    assert.equal(hook('pre-tool', 'claude', { tool_input: { command: 'git commit -m x' } }), '');
    // A new file that hasn't passed: no commit, in each agent's own words.
    writeFileSync(path.join(dir, 'a.txt'), 'x');
    const claude = JSON.parse(hook('pre-tool', 'claude', { tool_input: { command: 'git commit -am x' } }));
    assert.equal(claude.hookSpecificOutput.permissionDecision, 'deny');
    assert.match(claude.hookSpecificOutput.permissionDecisionReason, /make check/);
    const agy = JSON.parse(hook('pre-tool', 'agy', { toolCall: { name: 'run_command', args: { CommandLine: 'git push' } } }));
    assert.equal(agy.decision, 'deny');
    assert.equal(hook('pre-tool', 'codex', { tool_input: { command: 'ls' } }), '');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
