// install.sh against a local release tarball (AGENT_OFFICE_TARBALL), so nothing is downloaded. A
// release is the office binary and its LICENSE (make release); a shell script stands in for the binary.
import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const script = path.join(import.meta.dirname, '..', 'install.sh');

/** A release tarball whose office says it's version, or one that won't run here (runs: false). */
function setup(t: test.TestContext, runs = true) {
  const root = mkdtempSync(path.join(tmpdir(), 'agent-office-install-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));

  const release = path.join(root, 'release');
  mkdirSync(release);
  const office = path.join(release, 'agent-office');
  writeFileSync(office, runs ? '#!/bin/sh\necho "agent-office 0.1.999"\n' : '#!/bin/sh\nexit 126\n');
  chmodSync(office, 0o755);
  writeFileSync(path.join(release, 'LICENSE'), 'MIT\n');
  const tarball = path.join(root, 'agent-office-test.tar.gz');
  execFileSync('tar', ['-czf', tarball, '-C', release, 'agent-office', 'LICENSE']);

  const installDir = path.join(root, 'office');
  const binDir = path.join(root, 'bin');
  const run = () =>
    execFileSync('bash', [script], {
      env: {
        ...process.env,
        HOME: root,
        AGENT_OFFICE_TARBALL: tarball,
        AGENT_OFFICE_INSTALL_DIR: installDir,
        AGENT_OFFICE_BIN_DIR: binDir,
        AGENT_OFFICE_INSTALL_ONLY: '1',
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  return { installDir, binDir, run };
}

test('install.sh installs a release binary under the version it reports, with a launcher', (t) => {
  const { installDir, binDir, run } = setup(t);
  run();

  const installed = path.join(installDir, 'versions', 'v0.1.999');
  assert.ok(existsSync(path.join(installed, '.installed')), 'the release is installed');
  assert.ok(existsSync(path.join(installed, 'LICENSE')), 'with its licence');
  assert.equal(readFileSync(path.join(installDir, 'current'), 'utf8'), 'v0.1.999\n');
  assert.equal(execFileSync(path.join(binDir, 'hive-deck'), { encoding: 'utf8' }), 'agent-office 0.1.999\n', 'the launcher starts it');
  assert.equal(execFileSync(path.join(binDir, 'agent-office'), { encoding: 'utf8' }), 'agent-office 0.1.999\n', 'the legacy launcher starts it');
});

test('install.sh refuses a release that does not run on this computer', (t) => {
  const { installDir, run } = setup(t, false);
  assert.throws(run, (err: { stderr?: Buffer }) => /doesn't run on this computer/.test(String(err.stderr)));
  assert.ok(!existsSync(path.join(installDir, 'current')), 'nothing is left installed');
});
