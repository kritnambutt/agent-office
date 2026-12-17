import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { droppedPaths } from '../src/shared/drops.js';

function dataDir(t: { after(fn: () => void): void }) {
  const dir = mkdtempSync(path.join(tmpdir(), 'agent-office-drops-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test('dropped paths are typed the way a terminal types a dragged file', () => {
  assert.equal(droppedPaths(['/home/sam/proj/.agent-office/drops/w1/ab-shot.png']), '/home/sam/proj/.agent-office/drops/w1/ab-shot.png');
  assert.equal(droppedPaths(['/Users/sam/my proj/a.png', '/tmp/b.png']), '/Users/sam/my\\ proj/a.png /tmp/b.png');
  assert.equal(droppedPaths(["/Users/sam/it's (new)/café.png"]), "/Users/sam/it\\'s\\ \\(new\\)/café.png");
  assert.equal(droppedPaths(['C:\\Users\\sam\\proj\\a.png']), 'C:\\Users\\sam\\proj\\a.png');
  assert.equal(droppedPaths(['C:\\Users\\sam\\my proj\\a.png']), '"C:\\Users\\sam\\my proj\\a.png"');
});
