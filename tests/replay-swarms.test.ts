// The 🐝 tab's data (src/client/replay/swarms.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { running, segments, unread } from '../src/client/replay/swarms.ts';

test('a post names agents and points to posts', () => {
  assert.deepEqual(segments('@writer see #4 (#12) and issue#5 @x-2.'), [
    { t: 'mention', v: 'writer' },
    { t: 'text', v: ' see ' },
    { t: 'ref', v: 4 },
    { t: 'text', v: ' (' },
    { t: 'ref', v: 12 },
    { t: 'text', v: ') and issue#5 ' },
    { t: 'mention', v: 'x-2' },
    { t: 'text', v: '.' },
  ]);
  assert.deepEqual(segments('#1 first'), [{ t: 'ref', v: 1 }, { t: 'text', v: ' first' }]);
  assert.deepEqual(segments('plain'), [{ t: 'text', v: 'plain' }]);
  assert.deepEqual(segments(''), []);
});

test('unread and still running', () => {
  assert.equal(unread({ lastReadSeq: 7 }, 10), 3);
  assert.equal(unread({ lastReadSeq: 12 }, 10), 0);
  assert.equal(running({ phase: 'RUNNING' }), true);
  assert.equal(running({ phase: 'KILLED' }), false);
  assert.equal(running({ killed: true }), false);
});
