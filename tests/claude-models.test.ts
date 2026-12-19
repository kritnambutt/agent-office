// Claude Code's models in the pickers: listed by Claude Code itself (server providers/claude_models.go),
// with its aliases to fall back on, and the aliases' names learned from what sessions report.
import test from 'node:test';
import assert from 'node:assert/strict';
import { CLAUDE_MODELS, CLAUDE_MODEL_NAMES, PROVIDER_META, isValidClaudeModel } from '../src/shared/providers.js';
import { aliasName, claudeDefaultName, learnClaudeAliases } from '../src/client/ui/claude-names.js';

test('Claude Code takes its aliases and full model ids, nothing else', () => {
  for (const ok of [...CLAUDE_MODELS, 'claude-opus-4-8', 'claude-haiku-4-5-20251001', 'opus[1m]', 'claude-opus-4-8[1m]']) assert.equal(isValidClaudeModel(ok), true, ok);
  for (const bad of ['Opus', 'default', 'claude-opus', 'claude-Opus-4-8', 'opus[2m]', 'claude-opus-4-8 --x', '--model', 'gpt-5.5', '']) assert.equal(isValidClaudeModel(bad), false, bad);
  assert.equal(PROVIDER_META.claude.validModel, isValidClaudeModel);
});

test('its models come from Claude Code, with the aliases for when it cannot be asked', () => {
  const field = PROVIDER_META.claude.models!;
  assert.equal(field.catalog, true);
  assert.deepEqual(field.fixed?.map((m) => m.id), ['opus', 'fable', 'sonnet', 'haiku']);
});

test('an alias is called what its sessions say it runs, never an older model or another family', () => {
  assert.equal(aliasName('fable'), CLAUDE_MODEL_NAMES.fable);
  learnClaudeAliases([{ provider: 'claude', model: 'fable', usage: { model: 'claude-fable-9-1' } as never }]);
  assert.equal(aliasName('fable'), 'Fable 9.1');
  // Older than what it knows, another family (a fallback), or another provider: not learned.
  learnClaudeAliases([
    { provider: 'claude', model: 'fable', usage: { model: 'claude-fable-5-1' } as never },
    { provider: 'claude', model: 'haiku', usage: { model: 'claude-opus-9-9' } as never },
    { provider: 'codex', model: 'sonnet', usage: { model: 'claude-sonnet-9-9' } as never },
  ]);
  assert.equal(aliasName('fable'), 'Fable 9.1');
  assert.equal(aliasName('haiku'), CLAUDE_MODEL_NAMES.haiku);
  assert.equal(aliasName('sonnet'), CLAUDE_MODEL_NAMES.sonnet);
  // No model picked: what that ran on is the Default's note.
  learnClaudeAliases([{ provider: 'claude', usage: { model: 'claude-opus-5-5' } as never }]);
  assert.equal(claudeDefaultName(), 'Opus 5.5');
});
