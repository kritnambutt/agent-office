import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { homeRelative, listFolders } from '../src/server/folders.js';

// The elevator's folder picker: what's in a folder on the office's machine, which of it are git
// checkouts (and of which GitHub repository), and which are floors already.

function home(t: { after(fn: () => void): void }) {
  const root = mkdtempSync(path.join(tmpdir(), 'agent-office-folders-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const checkout = (rel: string, url?: string) => {
    const git = path.join(root, rel, '.git');
    mkdirSync(git, { recursive: true });
    writeFileSync(path.join(git, 'config'), `[core]\n\tbare = false\n${url ? `[remote "origin"]\n\turl = ${url}\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n` : ''}`);
    return path.join(root, rel);
  };
  return { root, checkout };
}

test('lists the folders in a folder, checkouts marked with their repository and floors with their id', async (t) => {
  const { root, checkout } = home(t);
  checkout('Desktop/hobby/social-platform', 'git@github.com:krit/social-platform.git');
  const playbook = checkout('Desktop/hobby/web-playbook', 'https://github.com/krit/web-playbook');
  checkout('Desktop/hobby/elsewhere', 'https://gitlab.com/krit/elsewhere.git');
  checkout('Desktop/hobby/no-origin');
  mkdirSync(path.join(root, 'Desktop/hobby/notes'));
  mkdirSync(path.join(root, 'Desktop/hobby/.cache'));
  mkdirSync(path.join(root, 'Desktop/hobby/node_modules'));
  writeFileSync(path.join(root, 'Desktop/hobby/todo.txt'), 'a file, not a folder');
  symlinkSync(path.join(root, 'Desktop/hobby/todo.txt'), path.join(root, 'Desktop/hobby/link-to-file'));

  const r = await listFolders('~/Desktop/hobby', [{ id: 'web-playbook', dir: playbook }], root);
  assert.equal(r.dir, '~/Desktop/hobby');
  assert.equal(r.parent, '~/Desktop');
  assert.deepEqual(r.folders, [
    { name: 'elsewhere', path: '~/Desktop/hobby/elsewhere', checkout: true },
    { name: 'no-origin', path: '~/Desktop/hobby/no-origin', checkout: true },
    { name: 'notes', path: '~/Desktop/hobby/notes' },
    { name: 'social-platform', path: '~/Desktop/hobby/social-platform', checkout: true, repo: 'krit/social-platform' },
    { name: 'web-playbook', path: '~/Desktop/hobby/web-playbook', checkout: true, repo: 'krit/web-playbook', floor: 'web-playbook' },
  ]);
});

test('starts in the home folder, and says why it cannot look somewhere', async (t) => {
  const { root } = home(t);
  mkdirSync(path.join(root, 'Desktop'));
  const r = await listFolders(undefined, [], root);
  assert.equal(r.dir, '~');
  assert.deepEqual(r.folders.map((f) => f.name), ['Desktop']);
  await assert.rejects(listFolders('~/missing', [], root), /There's no folder at ~\/missing/);
  writeFileSync(path.join(root, 'file'), 'x');
  await assert.rejects(listFolders('~/file', [], root), /~\/file isn't a folder/);
  // Outside the home folder it's the whole path, up to the top.
  assert.equal(homeRelative('/srv/code', root), '/srv/code');
  assert.equal((await listFolders('/', [], root)).parent, undefined);
});
