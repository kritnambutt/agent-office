// The contract tests: scenarios played on a real office (tests/contract/), whose recordings must
// match the fixtures recorded from the Node office. The Go office has to pass the ones it has
// ported (`go: true`; CONTRACT_OFFICE=go). After a deliberate change to what the office sends, record them again:
//   node --import tsx tests/contract/run.ts --update
import { describe, test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { differences, fixtureFile, record } from './contract/run.js';
import type { Recording } from './contract/recorder.js';
import { SCENARIOS } from './contract/scenarios.js';
import { onNode } from './contract/office.js';

describe(`contract (${process.env.CONTRACT_OFFICE || 'node'} office)`, { concurrency: true }, () => {
  for (const sc of SCENARIOS) {
    // The Go office plays the scenarios whose part of the office it has ported.
    test(sc.name, { timeout: 120_000, skip: !onNode() && !sc.go && 'not ported to Go yet' }, async () => {
      const want = JSON.parse(readFileSync(fixtureFile(sc.name), 'utf8')) as Recording;
      const diff = differences(want, await record(sc));
      assert.deepEqual(diff, [], diff.join('\n'));
    });
  }
});
