import type { AgentChoice, AgentProvider, ProjectMode, ProjectRole } from './protocol.js';

export const MAX_BUILDERS = 4;
export const GOAL_LIMIT = 5000;
export const PLAN_LIMIT = 4000;
export const REPORT_LIMIT = 2000;

export function projectCommand(text: string, mode: ProjectMode) {
  const goal = text.trim();
  const match = /^\/(solo|team|swarm)(?:\s+|$)/i.exec(goal);
  return match ? { mode: match[1].toLowerCase() as ProjectMode, goal: goal.slice(match[0].length) } : { mode, goal };
}

/** Only pick from the office's installed CLIs. Keep the configured model and effort on its provider. */
export function suggestedRoles(mode: ProjectMode, installed: AgentProvider[], preferred: AgentChoice): ProjectRole[] {
  if (!installed.length) return [];
  function pick(role: string, focus: string, ...order: AgentProvider[]): ProjectRole {
    const provider = [...order, preferred.provider].find((p) => installed.includes(p)) ?? installed[0];
    return { role, focus, ...(provider === preferred.provider ? preferred : { provider }) };
  }
  if (mode === 'solo') return [pick('Developer', 'Plan, implement and verify the goal.')];
  return [
    pick('Planner', 'Define the scope, boundaries and acceptance tests.', preferred.provider, 'claude', 'codex'),
    ...(mode === 'team'
      ? [pick('Developer', 'Implement the plan and run the relevant tests.', 'codex', 'opencode')]
      : [
          pick('Developer A', 'Build the core behavior and data contracts.', 'codex', 'opencode'),
          pick('Developer B', 'Handle integration, user experience and tests.', 'gemini', 'antigravity', 'opencode', 'claude'),
        ]),
    pick('Lead', 'Review the changes, integrate and verify the result.', preferred.provider, 'claude', 'codex'),
  ];
}

export function roleStage(count: number, i: number) {
  return count === 1 ? 'Solo' : i === 0 ? 'Plan' : i === count - 1 ? 'Review' : 'Build';
}
