import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { isLocalPath } from '../src/shared/floors.js';

// Checkouts already on the machine, made floors as they are, and floors that keep the office's own
// files in the office's folder (.agent-office/floors/<floor>/) rather than in their projects.

const run = (cwd: string, ...args: string[]) => execFileSync('git', ['-c', 'user.email=t@t', '-c', 'user.name=t', ...args], { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();

/** An office in `root/office`, and projects of its person's own here and there under `root`. */
function machine(t: { after(fn: () => void): void }) {
  const root = mkdtempSync(path.join(tmpdir(), 'agent-office-local-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const home = path.join(root, 'office');
  const dataDir = path.join(home, '.agent-office');
  mkdirSync(dataDir, { recursive: true });
  const project = (rel: string, origin?: string) => {
    const dir = path.join(root, rel);
    mkdirSync(dir, { recursive: true });
    run(dir, 'init', '-q', '-b', 'main');
    writeFileSync(path.join(dir, 'README.md'), rel);
    run(dir, 'add', '.');
    run(dir, 'commit', '-qm', 'first');
    if (origin) run(dir, 'remote', 'add', 'origin', `https://github.com/${origin}.git`);
    return dir;
  };
  return { root, home, dataDir, project };
}

const noop = () => {};

test('what someone typed is a folder when it starts at ~ or the root, never when it reads as a repository', () => {
  for (const s of ['~', '~/code/app', '/Users/sam/app', 'C:\\code\\app', 'D:/app', '\\\\server\\share']) assert.ok(isLocalPath(s), s);
  for (const s of ['acme/app', 'https://github.com/acme/app', 'git@github.com:acme/app.git', 'app', './app', '~sam/app', '', undefined]) assert.ok(!isLocalPath(s), String(s));
});
