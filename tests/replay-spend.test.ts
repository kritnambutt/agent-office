// The spend panel's numbers (src/client/replay/spend.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { cacheShare, cutShare, dayKey, lastDays, money, rangeSince, tokensOf } from '../src/client/replay/spend.ts';

test('the stretches start at midnight, today or days back', () => {
  const now = new Date(2026, 11, 16, 15, 30);
  assert.equal(rangeSince('today', now), new Date(2026, 11, 16).getTime());
  assert.equal(rangeSince('7d', now), new Date(2026, 11, 10).getTime());
  assert.equal(rangeSince('30d', now), new Date(2026, 10, 17).getTime());
  assert.equal(rangeSince('all', now), 0);
  assert.equal(dayKey(new Date(2026, 0, 5)), '2026-01-05');
});

test('the last days are each there, spent on or not, across a month', () => {
  const days = lastDays([{ day: '2026-12-01', cost: 2, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, calls: 1 }, { day: '2026-11-01', cost: 9, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, calls: 1 }], '2026-12-02', 3);
  assert.deepEqual(days.map((d) => [d.day, d.cost]), [['2026-11-30', 0], ['2026-12-01', 2], ['2026-12-02', 0]]);
});

test('money, tokens and the cache', () => {
  assert.equal(money({ cost: 1.5 }), '$1.50');
  assert.equal(money({ cost: 1.5, costUnknown: true }), '≥ $1.50');
  assert.equal(money({ cost: 0, costUnknown: true }), '—');
  assert.equal(tokensOf({ input: 1, output: 2, cacheRead: 3, cacheWrite: 4 }), 10);
  assert.equal(cacheShare({ input: 10, cacheRead: 80, cacheWrite: 10 }), 0.8);
  assert.equal(cacheShare({ input: 0, cacheRead: 0, cacheWrite: 0 }), null);
});

test('the share the savers cut is what they were handed less what they kept', () => {
  assert.equal(cutShare({ raw: 1000, kept: 250 }), 0.75);
  assert.equal(cutShare({ raw: 100, kept: 400 }), 0);
  assert.equal(cutShare({ raw: 0, kept: 0 }), null);
});
