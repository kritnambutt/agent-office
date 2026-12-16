// The Go server's message types are generated from src/shared/protocol.ts by way of a JSON Schema,
// which must be made again whenever the protocol changes (then `go generate ./internal/protocol`).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { GO_PROTOCOL_SCHEMA, protocolSchema } from '../scripts/gen-go-protocol.js';

test('internal/protocol/schema.json is up to date (node --import tsx scripts/gen-go-protocol.ts)', () => {
  assert.equal(readFileSync(GO_PROTOCOL_SCHEMA, 'utf8'), protocolSchema());
});
