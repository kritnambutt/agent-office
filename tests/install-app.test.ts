// install-app.sh (the macOS app, without quarantine) against a local app archive (HIVE_DECK_APP_ZIP),
// so nothing is downloaded. macOS's own commands (uname, ditto, xattr, open) are stand-ins on PATH,
// so it runs on Linux too.
import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const script = path.join(import.meta.dirname, '..', 'install-app.sh');

function shim(dir: string, name: string, body: string) {
  writeFileSync(path.join(dir, name), `#!/bin/sh\n${body}\n`);
  chmodSync(path.join(dir, name), 0o755);
}

function setup(t: test.TestContext, appVersion: string, os = 'Darwin') {
  const root = mkdtempSync(path.join(tmpdir(), 'hive-deck-app-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));

  const bin = path.join(root, 'shims');
  mkdirSync(bin);
  const log = path.join(root, 'calls.log');
  shim(bin, 'uname', `case "$1" in -s) echo ${os} ;; -m) echo arm64 ;; *) echo ${os} ;; esac`);
  shim(bin, 'ditto', `if [ "$1" = -x ]; then unzip -q "$3" -d "$4"; else cp -R "$1" "$2"; fi`);
  shim(bin, 'xattr', `echo "xattr $*" >>"${log}"`);
  shim(bin, 'open', `echo "open $*" >>"${log}"`);
  shim(bin, 'pgrep', 'exit 1');

  const build = path.join(root, 'build');
  mkdirSync(path.join(build, 'Hive Deck.app', 'Contents', 'MacOS'), { recursive: true });
  writeFileSync(path.join(build, 'Hive Deck.app', 'Contents', 'MacOS', 'hive-deck-desktop'), appVersion);
  const zip = path.join(root, 'hive-deck-desktop-darwin-arm64.zip');
  execFileSync('zip', ['-qr', zip, 'Hive Deck.app'], { cwd: build });

  const apps = path.join(root, 'Applications');
  const run = (extra: Record<string, string> = {}) =>
    execFileSync('bash', [script], {
      env: { ...process.env, PATH: `${bin}:${process.env.PATH}`, HOME: root, HIVE_DECK_APP_ZIP: zip, HIVE_DECK_APP_DIR: apps, ...extra },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  const calls = () => (existsSync(log) ? readFileSync(log, 'utf8') : '');
  return { apps, run, calls };
}

test('install-app.sh installs Hive Deck.app without quarantine and opens it', (t) => {
  const { apps, run, calls } = setup(t, 'v1');
  run();
  const app = path.join(apps, 'Hive Deck.app');
  assert.equal(readFileSync(path.join(app, 'Contents', 'MacOS', 'hive-deck-desktop'), 'utf8'), 'v1');
  assert.match(calls(), new RegExp(`xattr -dr com.apple.quarantine ${app.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\n`), 'quarantine is cleared on the installed app');
  assert.match(calls(), /open .*Hive Deck\.app/, 'it opens the app');
});

test('install-app.sh replaces an older app and can skip opening it', (t) => {
  const first = setup(t, 'old');
  first.run({ HIVE_DECK_NO_OPEN: '1' });
  assert.doesNotMatch(first.calls(), /open /);
  const second = setup(t, 'new');
  second.run({ HIVE_DECK_APP_DIR: first.apps, HIVE_DECK_NO_OPEN: '1' });
  assert.equal(readFileSync(path.join(first.apps, 'Hive Deck.app', 'Contents', 'MacOS', 'hive-deck-desktop'), 'utf8'), 'new');
  assert.ok(!existsSync(path.join(first.apps, '.Hive Deck.app.old')) && !existsSync(path.join(first.apps, '.Hive Deck.app.new')), 'no leftovers');
});

test('install-app.sh only installs on macOS', (t) => {
  const { apps, run } = setup(t, 'v1', 'Linux');
  assert.throws(run, (err: { stderr?: Buffer }) => /installs the macOS app/.test(String(err.stderr)));
  assert.ok(!existsSync(apps));
});
