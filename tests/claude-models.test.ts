// Claude Code's models in the pickers: the aliases and the older models by id, as its /model lists
// them, and the aliases' names learned from what sessions report, so they don't go stale.
import test from 'node:test';
import assert from 'node:assert/strict';
import { CLAUDE_MODELS, CLAUDE_MODEL_NAMES, CLAUDE_OLDER_MODELS, PROVIDER_META, isValidClaudeModel } from '../src/shared/providers.js';
import { aliasName, claudeDefaultName, learnClaudeAliases } from '../src/client/ui/claude-names.js';

test('Claude Code takes its aliases and full model ids, nothing else', () => {
  for (const ok of [...CLAUDE_MODELS, ...CLAUDE_OLDER_MODELS, 'claude-haiku-4-5-20251001']) assert.equal(isValidClaudeModel(ok), true, ok);
  for (const bad of ['Opus', 'claude-opus', 'claude-Opus-4-8', 'claude-opus-4-8[1m]', 'claude-opus-4-8 --x', '--model', 'gpt-5.5', '']) assert.equal(isValidClaudeModel(bad), false, bad);
  assert.equal(PROVIDER_META.claude.validModel, isValidClaudeModel);
});

test('the picker lists the aliases, then the older models under More models', () => {
  const field = PROVIDER_META.claude.models!;
  assert.deepEqual(field.fixed?.map((m) => m.id), ['opus', 'fable', 'sonnet', 'haiku']);
  assert.deepEqual(field.more?.map((m) => m.name), ['Fable 5.1', 'Haiku 4.5', 'Sonnet 5', 'Opus 5', 'Fable 5', 'Opus 4.8', 'Opus 4.7', 'Opus 4.6']);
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
