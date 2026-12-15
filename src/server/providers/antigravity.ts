// Antigravity CLI (`agy`): its hooks go in `.agents/hooks.json` of the folder each worker runs in
// (see ../antigravity.ts) and report on /hooks/antigravity, its subagents' own conversations
// included: those show around the worker's desk (see workers/inside.ts). It runs on the machine's
// own Antigravity login. Its spend isn't metered by the office, and no hook tells the office about a
// permission prompt: a worker waiting on one shows as working until it's answered.
import { addAntigravityHooks, normalizeAntigravityHook, removeAntigravityHooks, writeAntigravityHook } from '../antigravity.js';
import { noteInside, subagentAsked, subagentStarted, subagentStopped, subagentTool } from '../workers/inside.js';
import { reduceLifecycle } from '../workers/lifecycle.js';
import type { ProviderAdapter } from './types.js';

interface AntigravitySetup {
  /** The helper its hooks run. */
  hook: string;
}

export const antigravity: ProviderAdapter<undefined, AntigravitySetup> = {
  id: 'antigravity',
  prepare: ({ dataDir }) => ({ hook: writeAntigravityHook(dataDir) }),
  launch({ h: { info }, args, prompt, resumeSessionId, cwd, setup }) {
    addAntigravityHooks(cwd, info.id);
    if (info.model) args.push('--model', info.model);
    if (info.effort) args.push('--effort', info.effort);
    // Its conversation id is the first one its hooks name.
    if (resumeSessionId) args.push('--conversation', resumeSessionId);
    if (prompt) args.push('--prompt-interactive', prompt);
    // The hook commands find the helper, and the node to run it with, in the worker's environment.
    return { args, rotateToken: true, env: { AGENT_OFFICE_AGY_HOOK: setup.hook, AGENT_OFFICE_NODE: process.execPath } };
  },
  exited: ({ info }, cwd) => removeAntigravityHooks(cwd, info.id),
  titleNoise: /^(agy|antigravity)( cli)?$/i,
  hook: {
    strictJson: true,
    handle(h, event, payload) {
      const report = normalizeAntigravityHook(event, payload);
      if (!report) return false;
      const { info } = h;
      // From a subagent's own conversation: it's shown around the desk, and the worker's own status is left alone.
      if (report.subagent) {
        if (info.sessionId !== report.sessionId) return false;
        if (report.event === 'SessionStart') subagentStarted(info, report.subagent, '');
        else if (report.event === 'Stop') subagentStopped(info, report.subagent);
        else if (report.event === 'PreToolUse') subagentTool(info, report.subagent, '', report.detail ?? 'tool');
        else if (report.event === 'PostToolUseFailure') noteInside(info, 'tool', `${report.detail ?? 'tool'} ✗`, { agent: report.subagent, ok: false });
        h.emit();
        return true;
      }
      // A conversation started over inside the terminal: its first prompt may be the first the office hears of it.
      if (report.event === 'UserPromptSubmit' && info.sessionId && info.sessionId !== report.sessionId) {
        reduceLifecycle(h, { sessionId: report.sessionId, event: 'SessionStart', source: 'clear' });
      }
      if (report.event === 'PreToolUse' && report.spawn) subagentAsked(info, report.spawn.type, report.spawn.task);
      if (report.event === 'PostToolUseFailure') noteInside(info, 'tool', `${report.detail ?? 'tool'} ✗`, { ok: false });
      return reduceLifecycle(h, { ...report, input: report.command ? { command: report.command } : undefined });
    },
  },
};
