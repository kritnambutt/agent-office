// install.sh against a local release tarball (AGENT_OFFICE_TARBALL), with a stand-in pnpm so nothing
// is downloaded. Releases ship their dependency versions as pnpm-lock.yaml (upstream's release workflow).
import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const script = path.join(import.meta.dirname, '..', 'install.sh');

// A stand-in for pnpm: it notes the arguments of each `install` and whether the lockfile was there.
const FAKE_PNPM = `#!/bin/sh
[ "$1" = install ] || exit 0
echo "$* lock=$([ -f pnpm-lock.yaml ] && echo yes || echo no)" >>"$FAKE_PNPM_LOG"
`;

/** A release tarball with just enough in it, and a bin folder with the stand-in pnpm. */
function setup(t: test.TestContext, withLockfile: boolean) {
  const root = mkdtempSync(path.join(tmpdir(), 'agent-office-install-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));

  const pkg = path.join(root, 'release', 'package');
  mkdirSync(path.join(pkg, 'bin'), { recursive: true });
  writeFileSync(path.join(pkg, 'package.json'), JSON.stringify({ name: 'agent-office', version: '0.1.999' }));
  if (withLockfile) writeFileSync(path.join(pkg, 'pnpm-lock.yaml'), "lockfileVersion: '9.0'\n");
  writeFileSync(path.join(pkg, 'bin', 'agent-office.js'), '');
  const tarball = path.join(root, 'agent-office.tgz');
  execFileSync('tar', ['-czf', tarball, '-C', path.join(root, 'release'), 'package']);

  const bin = path.join(root, 'bin');
  mkdirSync(bin);
  writeFileSync(path.join(bin, 'pnpm'), FAKE_PNPM);
  chmodSync(path.join(bin, 'pnpm'), 0o755);
  const log = path.join(root, 'pnpm.log');
  const installDir = path.join(root, 'office');
  const run = () =>
    execFileSync('bash', [script], {
      env: {
        ...process.env,
        PATH: `${bin}${path.delimiter}${process.env.PATH}`,
        HOME: root,
        AGENT_OFFICE_TARBALL: tarball,
        AGENT_OFFICE_INSTALL_DIR: installDir,
        AGENT_OFFICE_BIN_DIR: '',
        AGENT_OFFICE_INSTALL_ONLY: '1',
        FAKE_PNPM_LOG: log,
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  return { log, installDir, run };
}

test('install.sh installs a release with pnpm, from its own lockfile and without install scripts', (t) => {
  const { log, installDir, run } = setup(t, true);
  run();

  assert.equal(readFileSync(log, 'utf8'), 'install --prod --frozen-lockfile --ignore-scripts --reporter=append-only lock=yes\n');
  const installed = path.join(installDir, 'versions', 'v0.1.999');
  assert.ok(existsSync(path.join(installed, '.installed')), 'the release is installed');
  assert.ok(existsSync(path.join(installed, 'pnpm-lock.yaml')), 'with its lockfile');
  assert.equal(readFileSync(path.join(installDir, 'current'), 'utf8'), 'v0.1.999\n');
});

test('install.sh refuses a release tarball without pnpm-lock.yaml', (t) => {
  const { log, installDir, run } = setup(t, false);
  assert.throws(run, (err: { stderr?: Buffer }) => /no pnpm-lock\.yaml/.test(String(err.stderr)));
  assert.ok(!existsSync(log), 'pnpm never ran');
  assert.ok(!existsSync(path.join(installDir, 'versions', 'v0.1.999')), 'nothing is left installed');
});
