import test from 'node:test';
import assert from 'node:assert/strict';
import { AGENT_PROVIDERS, CLAUDE_MODELS, CLAUDE_MODEL_NAMES, PROVIDER_META, claudeModelName, isValidCodexModel, isValidDshModel } from '../src/shared/providers.js';
import { isAgentProvider } from '../src/shared/protocol.js';

test('dsh is a provider the wire accepts, and the others still are', () => {
  assert.equal(isAgentProvider('dsh'), true);
  assert.equal(isAgentProvider('pi'), true);
  for (const provider of ['claude', 'opencode', 'codex', 'custom']) assert.equal(isAgentProvider(provider), true);
  assert.equal(isAgentProvider('deepseek'), false);
  assert.equal(isAgentProvider(undefined), false);
});

test('a DeepSeek Harness model is bounded by length and control characters only', () => {
  // Catalog ids are opaque: no provider/model shape is imposed on them.
  assert.equal(isValidDshModel('deepseek-v4-pro'), true);
  assert.equal(isValidDshModel('Some Vendor/Model-2.1'), true);
  assert.equal(isValidDshModel('x'.repeat(256)), true);
  assert.equal(isValidDshModel('x'.repeat(257)), false);
  assert.equal(isValidDshModel(''), false);
  assert.equal(isValidDshModel('pro\u0000'), false);
  assert.equal(isValidDshModel('pro\u200b'), false, 'format characters are rejected too');
  assert.equal(isValidDshModel(42), false);
  assert.equal(isValidDshModel(undefined), false);
});

test('every provider the office knows the CLI of takes a model and (where supported) an effort, with the fields to pick them', () => {
  for (const provider of AGENT_PROVIDERS) {
    const meta = PROVIDER_META[provider];
    if (provider === 'custom') {
      // A custom --agent is run as it is: the hire dialog says where its model comes from instead.
      assert.equal(meta.validModel, undefined);
      assert.equal(meta.takesEffort, undefined);
      assert.ok(meta.unpicked);
      continue;
    }
    assert.ok(meta.validModel && meta.invalidModel, `${provider} takes a model`);
    // Cursor's effort is part of its model id (`model[effort=high]`), so it has no effort field of its own.
    if (provider === 'cursor' || provider === 'gemini') assert.equal(meta.takesEffort, undefined);
    else assert.ok(meta.takesEffort, `${provider} takes an effort`);
    assert.ok(meta.models?.unset && meta.models.hint, `${provider} has its model field`);
    // A model picked from a list has one to pick from; a typed one says what's wrong with a bad one.
    if (meta.models.pick === 'list') assert.ok(meta.models.fixed?.length || meta.models.catalog, `${provider} has models to list`);
    if (meta.models.pick === 'typed' || meta.models.catalog) assert.ok(meta.models.invalid && meta.models.max, `${provider} checks a typed model`);
    for (const m of meta.models.fixed ?? []) assert.equal(meta.validModel(m.id), true, `${provider} takes its own ${m.id}`);
  }
});

test('Codex model ids are argv-safe', () => {
  assert.equal(isValidCodexModel('gpt-5.5'), true);
  assert.equal(isValidCodexModel('openai/gpt-oss-20b'), true);
  assert.equal(isValidCodexModel('-m'), false);
  assert.equal(isValidCodexModel('gpt-5.5 --yolo'), false);
  assert.equal(isValidCodexModel('gpt"5'), false);
  assert.equal(isValidCodexModel('x'.repeat(129)), false);
  assert.equal(isValidCodexModel(''), false);
});

test('Claude models go by the name of the model, not only its family', () => {
  // Every alias says which model it stands for.
  for (const alias of CLAUDE_MODELS) assert.match(CLAUDE_MODEL_NAMES[alias], /^[A-Z][a-z]+ \d+(\.\d+)?$/);
  assert.deepEqual(PROVIDER_META.claude.models?.fixed?.map((m) => m.name), CLAUDE_MODELS.map((m) => CLAUDE_MODEL_NAMES[m]));
  // And so does the id a session reports.
  assert.equal(claudeModelName('claude-opus-5-5'), 'Opus 5.5');
  assert.equal(claudeModelName('claude-fable-5-1'), 'Fable 5.1');
  assert.equal(claudeModelName('claude-haiku-4-5-20251001'), 'Haiku 4.5');
  assert.equal(claudeModelName('claude-sonnet-5'), 'Sonnet 5');
  assert.equal(claudeModelName('claude-sonnet-4-20250514'), 'Sonnet 4');
  assert.equal(claudeModelName('claude-opus-4-1-20250805'), 'Opus 4.1');
  assert.equal(claudeModelName('claude-3-5-sonnet-20241022'), 'Sonnet 3.5');
  assert.equal(claudeModelName('claude-opus-5-5[1m]'), 'Opus 5.5');
  assert.equal(claudeModelName('us.anthropic.claude-opus-5-5-v1:0'), 'Opus 5.5');
  assert.equal(claudeModelName('gpt-5.5'), undefined);
  assert.equal(claudeModelName('<synthetic>'), undefined);
});
