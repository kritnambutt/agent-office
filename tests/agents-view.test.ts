import test from 'node:test';
import assert from 'node:assert/strict';
import { duration, line, percent, shares, type Point, type Row } from '../src/client/replay/agents.js';

const pt = (at: number, input: number): Point => ({ at, input, output: 0, cache: 0, cost: 0 });

test('the Agents tab reads tokens, shares and times plainly', () => {
  assert.equal(line([pt(0, 0)], 100, 10), '');
  assert.equal(line([pt(0, 0), pt(10, 5), pt(20, 10)], 100, 10), '0.0,10.0 50.0,5.0 100.0,0.0');
  assert.equal(line([pt(5, 1), pt(5, 2)], 100, 10), '0.0,5.0 100.0,0.0');
  assert.equal(percent(1, 3), '33%');
  assert.equal(percent(1, 0), '—');
  assert.equal(duration(450), '450ms');
  assert.equal(duration(12_000), '12s');
  assert.equal(duration(5_400_000), '1.5h');
  const row = (worker: string, tokens: number): Row => ({ worker, live: false, last: 0, tokens, cost: 0, context: 0, toolCalls: 0, toolFails: 0, turns: { done: 0, failed: 0, interrupted: 0, totalMs: 0 }, compacts: 0 });
  assert.deepEqual(shares([row('a', 1), row('b', 5), row('c', 0), row('d', 2)], 2), [{ name: 'b', tokens: 5 }, { name: 'd', tokens: 2 }, { name: '1 other', tokens: 1 }]);
});
