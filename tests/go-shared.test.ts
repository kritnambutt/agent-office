// The Go server takes its help text, weathers and providers from the TypeScript one, through a
// generated file: it must be regenerated whenever they change.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { GO_SHARED, goShared } from '../scripts/gen-go-shared.js';

test('internal/shared/shared_gen.go is up to date (node --import tsx scripts/gen-go-shared.ts)', () => {
  assert.equal(readFileSync(GO_SHARED, 'utf8'), goShared());
});
