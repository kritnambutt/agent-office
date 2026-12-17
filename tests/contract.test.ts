// The contract tests: scenarios played on the real office (tests/contract/, dist/go/agent-office),
// whose recordings must match the fixtures (first recorded from the Node office the Go one replaced).
// After a deliberate change to what the office sends, record them again:
//   node --import tsx tests/contract/run.ts --update
import { describe, test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { differences, fixtureFile, record } from './contract/run.js';
import type { Recording } from './contract/recorder.js';
import { SCENARIOS } from './contract/scenarios.js';

describe('contract', { concurrency: true }, () => {
  for (const sc of SCENARIOS) {
    test(sc.name, { timeout: 120_000 }, async () => {
      const want = JSON.parse(readFileSync(fixtureFile(sc.name), 'utf8')) as Recording;
      const diff = differences(want, await record(sc));
      assert.deepEqual(diff, [], diff.join('\n'));
    });
  }
});
