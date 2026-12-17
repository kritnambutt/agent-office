// Writes internal/changes/testdata/node.json: what the Node office's Changes window
// (src/server/changes.ts) makes of a few git checkouts, for the Go office's internal/changes. Each
// scenario is a list of steps the Go test plays again on a fresh repository of its own. Run again
// only if the Node side changes:
//   node --import tsx scripts/go-changes-vectors.ts
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { Changes, type ChangesTarget } from '../src/server/changes.js';
import type { ChangesState } from '../src/shared/protocol.js';

// The same identity and no one's own git config, here and in the Go test.
Object.assign(process.env, {
  GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@t', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@t',
  GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_NOSYSTEM: '1',
});

type Step =
  | { write: [string, string] }
  | { rm: string }
  | { git: string[] }
  | { state: true }
  | { diff: string }
  | { file: string; side: 'old' | 'new' }
  | { commit: string }
  | { discard: string | null }
  | { pr: string };

interface Scenario {
  name: string;
  /** The branch the office was opened on. */
  base?: string;
  worktreeBase?: string;
  /** No first commit. */
  empty?: boolean;
  steps: Step[];
}

const scenarios: Scenario[] = [
  {
    name: 'changes on the base branch',
    base: 'main',
    steps: [
      { write: ['README.md', '# demo\nmore\n'] },
      { write: ['new.txt', 'one\ntwo'] },
      { rm: 'assets/gone.gif' },
      { write: ['bin.dat', 'a\u0000b'] },
      { git: ['mv', 'assets/logo.png', 'assets/brand.png'] },
      ...['B.txt', 'a.txt', '_x.txt', '10.txt', '2.txt', 'src/a-b.ts', 'src/a.ts', 'src/a_b.ts', 'Z/y', 'z.txt', 'é.txt', 'e.txt'].map((p) => ({ write: [p, 'x\n'] as [string, string] })),
      { state: true },
      { diff: 'README.md' },
      { diff: 'new.txt' },
      { diff: 'assets/gone.gif' },
      { diff: 'assets/brand.png' },
      { diff: 'nothing.txt' },
      { file: 'assets/brand.png', side: 'old' },
      { file: 'assets/brand.png', side: 'new' },
      { file: 'assets/gone.gif', side: 'old' },
      { file: 'assets/gone.gif', side: 'new' },
      { file: 'README.md', side: 'new' },
      { commit: '   ' },
      { pr: 'Title' },
      { pr: ' ' },
      { discard: 'README.md' },
      { discard: 'nothing.txt' },
      { state: true },
      { discard: null },
      { state: true },
    ],
  },
  {
    name: 'a branch of its own',
    base: 'main',
    steps: [
      { git: ['checkout', '-q', '-b', 'feat'] },
      { write: ['a.ts', 'export const a = 1;\n'] },
      { git: ['add', '-A'] },
      { git: ['commit', '-q', '-m', 'Add a'] },
      { write: ['a.ts', 'export const a = 2;\n'] },
      { state: true },
      { pr: 'Add a' },
      { commit: `A subject that is a good deal longer than sixty characters, to be cut\n\nbody` },
      { state: true },
      { pr: 'Add a' },
      { diff: 'a.ts' },
    ],
  },
  {
    name: 'a worktree on a commit',
    worktreeBase: 'main',
    steps: [
      { git: ['checkout', '-q', '-b', 'office/x'] },
      { write: ['b.ts', 'b\n'] },
      { git: ['add', '-A'] },
      { git: ['commit', '-q', '-m', 'Add b'] },
      { state: true },
    ],
  },
  {
    name: 'a pull request already open',
    base: 'main',
    steps: [
      { git: ['checkout', '-q', '-b', 'has-pr'] },
      { write: ['c.ts', 'c\n'] },
      { git: ['add', '-A'] },
      { git: ['commit', '-q', '-m', 'Add c'] },
      { state: true },
      { pr: 'Again' },
    ],
  },
  { name: 'no commits yet', empty: true, base: 'main', steps: [{ write: ['x.txt', 'x'] }, { state: true }, { diff: 'x.txt' }] },
];

const blank = (s: ChangesState) => ({ ...s, at: 0, files: s.files.map((f) => ({ ...f, sig: f.sig ? 'sig' : '' })) });

const out: { name: string; base?: string; worktreeBase?: string; empty?: boolean; steps: (Step & { result?: unknown; toasts?: string[] })[] }[] = [];
const root = mkdtempSync(path.join(tmpdir(), 'changes-vectors-'));
for (const sc of scenarios) {
  const dir = path.join(root, String(out.length));
  mkdirSync(path.join(dir, 'assets'), { recursive: true });
  const git = (...args: string[]) => execFileSync('git', args, { cwd: dir, stdio: 'ignore' });
  git('init', '-q', '-b', 'main');
  if (!sc.empty) {
    writeFileSync(path.join(dir, 'assets', 'logo.png'), 'old picture');
    writeFileSync(path.join(dir, 'assets', 'gone.gif'), 'deleted picture');
    writeFileSync(path.join(dir, 'README.md'), '# demo\n');
    git('add', '.');
    git('commit', '-qm', 'init');
  }
  const target: ChangesTarget = { name: 'Worker 1', cwd: dir, rel: 'wt', worktreeBase: sc.worktreeBase };
  const toasts: string[] = [];
  const changes = new Changes(dir, sc.base, (id) => (id === 'w1' ? target : undefined), (branch) => (branch === 'has-pr' ? { number: 7, url: 'https://github.com/o/r/pull/7' } : undefined), {
    state() {},
    toast: (text) => void toasts.push(text),
    refreshGitHub() {},
  });
  const steps: (Step & { result?: unknown; toasts?: string[] })[] = [];
  for (const step of sc.steps) {
    let result: unknown;
    toasts.length = 0;
    if ('write' in step) {
      mkdirSync(path.dirname(path.join(dir, step.write[0])), { recursive: true });
      writeFileSync(path.join(dir, step.write[0]), step.write[1]);
    }
    else if ('rm' in step) rmSync(path.join(dir, step.rm));
    else if ('git' in step) git(...step.git);
    else if ('state' in step) result = blank(await (changes as unknown as { compute(w: { workerId: string }, t: ChangesTarget): Promise<ChangesState> }).compute({ workerId: 'w1' }, target));
    else if ('diff' in step) result = await changes.diff('w1', step.diff);
    else if ('file' in step) {
      const r = await changes.file('w1', step.file, step.side);
      result = 'error' in r ? r : { type: r.type, body: r.body.toString('utf8') };
    } else if ('commit' in step) result = (await changes.commit('w1', step.commit, 'Ada')) ?? null;
    else if ('discard' in step) {
      // Discarding one file looks it up in the last list the window was sent.
      changes.watch('w1', 'c1');
      await new Promise((r) => setTimeout(r, 300));
      result = (await changes.discard('w1', step.discard ?? undefined, 'Ada')) ?? null;
      changes.unwatch('w1', 'c1');
    } else if ('pr' in step) result = (await changes.pullRequest('w1', step.pr, 'body', 'Ada')) ?? null;
    steps.push(result === undefined ? step : { ...step, result, toasts: [...toasts] });
  }
  changes.stop();
  out.push({ name: sc.name, base: sc.base, worktreeBase: sc.worktreeBase, empty: sc.empty, steps });
}
rmSync(root, { recursive: true, force: true });
mkdirSync('internal/changes/testdata', { recursive: true });
writeFileSync('internal/changes/testdata/node.json', JSON.stringify(out, null, 1) + '\n');
console.log(`wrote ${out.length} scenarios`);
