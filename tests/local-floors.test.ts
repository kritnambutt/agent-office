import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { Building, type FloorDef } from '../src/server/building.js';
import { dataDirOf, floorDataDir, localCheckout, makeFloorData, newFloorData } from '../src/server/floordata.js';
import { Worktrees, worktreesHome } from '../src/server/worktrees.js';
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

test('a checkout on this machine becomes a floor as it is: nothing cloned, its data in the office’s folder', async (t) => {
  const m = machine(t);
  const dir = m.project('hobby/social-platform', 'sam/social-platform');
  const building = new Building(m.dataDir, path.join(m.root, 'workspace'));
  let started: FloorDef | undefined;

  const r = await building.add(dir, 'Sam', (def) => (started = def));
  assert.equal(typeof r, 'object', String(r));
  const def = r as FloorDef;
  assert.equal(started, def);
  assert.equal(def.dir, dir);
  assert.equal(def.name, 'social-platform');
  assert.equal(def.id, 'social-platform');
  assert.equal(def.repo, 'sam/social-platform');
  assert.equal(def.data, path.join(m.dataDir, 'floors', 'social-platform'));
  assert.equal(floorDataDir(def), def.data);
  assert.ok(!existsSync(path.join(m.root, 'workspace')), 'nothing was cloned');
  assert.ok(!existsSync(path.join(dir, '.agent-office')), 'nothing of the office’s in the project');

  // Kept across a restart.
  const again = new Building(m.dataDir, path.join(m.root, 'workspace')).list();
  assert.deepEqual(again.map((d) => [d.id, d.dir, d.data]), [['social-platform', dir, def.data]]);
});

test('~ is the home folder, and a checkout without a GitHub origin is a floor too', async (t) => {
  const m = machine(t);
  const dir = m.project('home/web-playbook');
  assert.equal(localCheckout('~/web-playbook', path.join(m.root, 'home')), dir);
  const building = new Building(m.dataDir, m.home);
  const r = await building.add(dir, 'Sam', noop);
  assert.equal((r as FloorDef).repo, undefined);
  assert.equal((r as FloorDef).name, 'web-playbook');
});

test("folders that can't be floors say why", async (t) => {
  const m = machine(t);
  const dir = m.project('hobby/app', 'sam/app');
  mkdirSync(path.join(dir, 'src'));
  const plain = path.join(m.root, 'plain');
  mkdirSync(plain);
  writeFileSync(path.join(m.root, 'file.txt'), 'x');
  const building = new Building(m.dataDir, m.home);

  assert.match(String(await building.add(path.join(m.root, 'nope'), 'Sam', noop)), /There's no folder at/);
  assert.match(String(await building.add(path.join(m.root, 'file.txt'), 'Sam', noop)), /isn't a folder/);
  assert.match(String(await building.add(plain, 'Sam', noop)), /isn't a git checkout/);
  assert.match(String(await building.add(path.join(dir, 'src'), 'Sam', noop)), /is inside the checkout at .*add that folder instead/);

  assert.equal(typeof (await building.add(dir, 'Sam', noop)), 'object');
  assert.match(String(await building.add(dir, 'Sam', noop)), /is already a floor/);
  // Another checkout of the same repository: one floor each.
  const twin = m.project('elsewhere/app', 'sam/app');
  assert.match(String(await building.add(twin, 'Sam', noop)), /sam\/app already has a floor/);
  assert.equal(building.list().length, 1);
});

test('a floor taken off and added again moves back into the same data folder; another checkout of the same name gets its own', async (t) => {
  const m = machine(t);
  const a = m.project('hobby/app', 'sam/app');
  const b = m.project('work/app', 'acme/app');
  const building = new Building(m.dataDir, m.home);
  const first = (await building.add(a, 'Sam', noop)) as FloorDef;
  makeFloorData(first.data!, first.dir, first.repo);
  writeFileSync(path.join(first.data!, 'chat.jsonl'), '{"text":"hi"}\n');
  building.remove(first.id);

  const other = (await building.add(b, 'Sam', noop)) as FloorDef;
  makeFloorData(other.data!, other.dir, other.repo);
  assert.notEqual(other.data, first.data, 'the second app gets a folder of its own');
  assert.equal(other.data, path.join(m.dataDir, 'floors', 'app-2'));

  building.remove(other.id);
  const back = (await building.add(a, 'Sam', noop)) as FloorDef;
  assert.equal(back.data, first.data);
  assert.equal(readFileSync(path.join(back.data!, 'chat.jsonl'), 'utf8'), '{"text":"hi"}\n');
  assert.deepEqual(JSON.parse(readFileSync(path.join(back.data!, 'floor.json'), 'utf8')), { dir: a, repo: 'sam/app' });
});

test('a checkout that has the office’s data in its own .agent-office from before keeps it there', (t) => {
  const m = machine(t);
  const dir = m.project('hobby/old');
  mkdirSync(path.join(dir, '.agent-office'));
  assert.equal(newFloorData(m.dataDir, 'old', dir), undefined);
  assert.equal(floorDataDir({ dir }), path.join(dir, '.agent-office'));
});

test('agent-office prune finds where the floor of a checkout keeps its data', async (t) => {
  const m = machine(t);
  const dir = m.project('hobby/app');
  const elsewhere = m.project('hobby/legacy');
  const building = new Building(m.dataDir, m.home);
  const def = (await building.add(dir, 'Sam', noop)) as FloorDef;
  assert.equal(dataDirOf(dir, m.home), def.data);
  assert.equal(dataDirOf(elsewhere, m.home), path.join(elsewhere, '.agent-office'));
  assert.equal(dataDirOf(dir, path.join(m.root, 'no-office')), path.join(dir, '.agent-office'));
});

test('a floor whose data is in the office’s folder gets its worktrees there too, and the project none', async (t) => {
  const m = machine(t);
  const dir = m.project('hobby/app');
  const other = m.project('hobby/api');
  const data = path.join(m.dataDir, 'floors', 'app');
  mkdirSync(data, { recursive: true });
  assert.equal(worktreesHome(dir), path.join(dir, '.agent-office', 'worktrees'));
  assert.equal(worktreesHome(dir, path.join(dir, '.agent-office')), path.join(dir, '.agent-office', 'worktrees'));
  assert.equal(worktreesHome(dir, path.join(dir, 'data')), path.join(dir, '.agent-office', 'worktrees'), 'data in the project keeps them where they always were');
  assert.equal(worktreesHome(dir, data), path.join(data, 'worktrees'));

  const trees = new Worktrees(dir, data);
  const made = trees.create('bolt-1');
  assert.equal(typeof made, 'object', String(made));
  const wt = made as Exclude<typeof made, string>;
  const abs = path.join(dir, wt.path);
  assert.equal(abs, path.join(data, 'worktrees', 'bolt-1'));
  assert.ok(existsSync(path.join(abs, 'README.md')));
  assert.ok(!existsSync(path.join(dir, '.agent-office')), 'nothing in the project');
  assert.ok(trees.owns(abs));

  // A worker across repositories: the other project's worktree goes in this floor's workspace.
  const across = new Worktrees(other).create('pip-1', 'api', dir, trees.home);
  assert.equal(typeof across, 'object', String(across));
  assert.equal(path.join(dir, (across as { path: string }).path), path.join(data, 'worktrees', 'pip-1', 'api'));
  assert.ok(!existsSync(path.join(other, '.agent-office')));

  const listed = await trees.list();
  assert.deepEqual(listed.worktrees.map((w) => w.branch), ['office/bolt-1']);
  writeFileSync(path.join(abs, 'new.txt'), 'x');
  assert.equal((await trees.inspect(wt)).dirty, 1);
  assert.equal(await trees.remove(wt, 'all'), undefined);
  assert.ok(!existsSync(abs));
  assert.deepEqual(readdirSync(path.join(data, 'worktrees')), ['pip-1']);
});
