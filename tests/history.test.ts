import test from 'node:test';
import assert from 'node:assert/strict';
import { appendFileSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import headless from '@xterm/headless';
import serialize from '@xterm/addon-serialize';
import { findLine, searchKey, snippet } from '../src/shared/search.js';
import type { ChatLine } from '../src/shared/protocol.js';

function dataDir(t: { after(fn: () => void): void }) {
  const dir = mkdtempSync(path.join(tmpdir(), 'agent-office-history-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function terminal(cols = 80, rows = 10) {
  const term = new headless.Terminal({ cols, rows, scrollback: 3000, allowProposedApi: true });
  const ser = new serialize.SerializeAddon();
  term.loadAddon(ser as any);
  const write = (data: string) => new Promise<void>((resolve) => term.write(data, resolve));
  return { term, ser, write };
}

const line = (text: string, name = 'Sam', at = Date.now()): ChatLine => ({ from: 'x', name, color: '#ef476f', text, at });

test('snippets cut long lines down around the match', () => {
  const long = `${'a '.repeat(200)}NEEDLE${' b'.repeat(200)}`;
  const s = snippet(long, 'needle', 60);
  assert.ok(s.includes('NEEDLE'));
  assert.ok(s.startsWith('…') && s.endsWith('…'));
  assert.ok(s.length <= 62);
});
