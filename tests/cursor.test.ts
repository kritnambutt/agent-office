import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { isValidCursorModel } from '../src/shared/providers.js';

function scratch(t: { after(fn: () => void): void }): string {
  const dir = mkdtempSync(path.join(tmpdir(), 'agent-office-cursor-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

const hooksFile = (cwd: string) => path.join(cwd, '.cursor', 'hooks.json');
const readHooks = (cwd: string) => JSON.parse(readFileSync(hooksFile(cwd), 'utf8')) as { version: number; hooks: Record<string, { command: string; timeout?: number }[]> };

test('Cursor model ids are checked before they reach the command line', () => {
  for (const ok of ['gpt-5', 'sonnet-4-thinking', 'composer-2.5', 'claude-opus-4-8[context=1m,effort=high,fast=false]']) assert.equal(isValidCursorModel(ok), true, ok);
  for (const bad of ['', '--force', '-m', 'gpt 5', 'gpt-5[effort]', 'gpt-5[effort=high', 'gpt-5]', 'a/b', 'gpt-5;rm', 'gpt\u00005', 'x'.repeat(129), 42, undefined]) {
    assert.equal(isValidCursorModel(bad), false, String(bad));
  }
});
