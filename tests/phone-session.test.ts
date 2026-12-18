// The phone's chat and files for a worker (src/client/phone/chat.ts and files.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { crumbs, groupMessages, sizeLabel, stepsLabel, type ChatMessage } from '../src/client/phone/shape.js';


const step = (tool: string): ChatMessage => ({ role: 'step', tool, text: tool });

test('a run of steps folds into one group; what was said stays on its own', () => {
  const ms: ChatMessage[] = [{ role: 'you', text: 'hi' }, step('Read'), step('Edit'), { role: 'agent', text: 'done' }, step('Bash'), { role: 'note', text: 'Finished' }];
  assert.deepEqual(groupMessages(ms).map((g) => [g.kind, g.messages.length]), [['say', 1], ['steps', 2], ['say', 1], ['steps', 1], ['note', 1]]);
});

test('folded steps say how many and which tools, most used first', () => {
  assert.equal(stepsLabel([step('Read')]), '1 step · Read');
  assert.equal(stepsLabel([step('Read'), step('Edit'), step('Edit')]), '3 steps · Edit ×2, Read');
  assert.equal(stepsLabel(['A', 'B', 'C', 'D'].map(step)), '4 steps · A, B, C…');
});

test('files: sizes as people say them, and the way back up a path', () => {
  assert.deepEqual([undefined, 512, 2048, 3.5 * 1024 * 1024].map(sizeLabel), ['0 B', '512 B', '2 KB', '3.5 MB']);
  assert.deepEqual(crumbs(''), [['Files', '']]);
  assert.deepEqual(crumbs('src/ui/'), [['Files', ''], ['src', 'src'], ['ui', 'src/ui']]);
});
