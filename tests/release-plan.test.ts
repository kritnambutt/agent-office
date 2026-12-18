import test from 'node:test';
import assert from 'node:assert/strict';
import { baseline, scope, shouldBuild } from '../scripts/release-plan.mjs';
import { setVersion } from '../scripts/set-version.mjs';

const published = [
  { tag_name: 'v0.0.1' },
  { tag_name: 'office-v0.0.3', prerelease: true },
  { tag_name: 'v0.0.4', draft: true },
];

test('desktop and web releases compare against independent published versions', () => {
  assert.deepEqual(baseline('v0.0.2', published, '0.0.2'), { target: 'desktop', base: 'v0.0.1' });
  assert.deepEqual(baseline('office-v0.0.10', published, '0.0.1'), { target: 'web', base: 'office-v0.0.3' });
  assert.equal(baseline('office-v0.0.1', published.slice(0, 1), '0.0.1').base, 'v0.0.1');
  for (const invalid of ['v0.0.1', 'office-v0.0.2', 'v1', 'v1.0.0-beta', 'office-v01.0.0']) {
    assert.throws(() => baseline(invalid, published, '0.0.2'));
  }
});

test('a desktop tag sets the version, so package.json needs no bump first', () => {
  assert.deepEqual(baseline('v0.0.3', published, '0.0.2'), { target: 'desktop', base: 'v0.0.1' });
  assert.throws(() => baseline('v0.0.2', published, '0.0.3'), /older than package.json/);
  const pkg = '{\n  "name": "hive-deck",\n  "version": "0.0.2",\n  "dependencies": { "x": "1.0.0" }\n}\n';
  assert.equal(setVersion(pkg, 'v0.0.3'), pkg.replace('0.0.2', '0.0.3'));
  assert.throws(() => setVersion(pkg, 'office-v0.0.3'));
  assert.throws(() => setVersion('{}', 'v0.0.3'));
});

test('3D-only edits build just the web archive until the next desktop release', () => {
  const files = ['src/client/world/sky.ts', 'src/client/features/dog/world.ts', 'package.json', 'README.md'];
  const parts = scope(files, false);
  assert.deepEqual(parts, ['3d']);
  assert.ok(shouldBuild('web', parts));
  assert.ok(!shouldBuild('desktop', parts));
  assert.ok(shouldBuild('desktop', scope([...files, 'internal/office/office.go'], false)));
  assert.ok(shouldBuild('desktop', scope(files, true)));
});

test('version alone, tests, CI and outside docs do not produce an installer', () => {
  assert.deepEqual(scope(['package.json', 'docs/desktop.md', 'internal/web/office_test.go', '.github/workflows/ci.yml', 'tests/t.test.ts'], false), []);
  assert.deepEqual(scope(['Casks/hive-deck.rb', 'install-app.sh', 'scripts/update-cask.sh', 'scripts/set-version.mjs'], false), [], 'the cask update after a release starts no new one');
  const parts = scope(['docs/knowledge/README.md', 'src/shared/avatar.ts', 'desktop/main.go'], false);
  assert.deepEqual(parts, ['desktop', 'harness', 'shared']);
  assert.ok(!shouldBuild('web', parts));
  assert.ok(shouldBuild('desktop', parts));
});
