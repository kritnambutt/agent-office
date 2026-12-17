import test from 'node:test';
import assert from 'node:assert/strict';
import { isValidGrokModel, isValidMuseModel, isValidOpenCodeModel } from '../src/shared/providers.js';

test('OpenCode model ids require provider/model and reject whitespace or control characters', () => {
  assert.equal(isValidOpenCodeModel('openai/gpt-5'), true);
  assert.equal(isValidOpenCodeModel('openrouter/deepseek/deepseek-r1'), true);
  assert.equal(isValidOpenCodeModel('gpt-5'), false);
  assert.equal(isValidOpenCodeModel('openai/gpt 5'), false);
  assert.equal(isValidOpenCodeModel('openai/gpt\n5'), false);
  assert.equal(isValidOpenCodeModel(`openai/${'x'.repeat(256)}`), false);
});

const ids = (models: { id: string }[]) => models.map((m) => m.id);

test('Grok model ids are argv-safe tokens without a provider prefix', () => {
  assert.equal(isValidGrokModel('grok-4.6'), true);
  assert.equal(isValidGrokModel('grok-4.7-build-fast'), true);
  assert.equal(isValidGrokModel('openai/gpt-5'), false);
  assert.equal(isValidGrokModel('grok 4.6'), false);
  assert.equal(isValidGrokModel('x'.repeat(65)), false);
});

test('Muse model ids are argv-safe tokens without a provider prefix', () => {
  assert.equal(isValidMuseModel('muse-spark-1.3-contributor'), true);
  assert.equal(isValidMuseModel('openai/gpt-5'), false);
  assert.equal(isValidMuseModel('muse spark'), false);
  assert.equal(isValidMuseModel('x'.repeat(129)), false);
});
