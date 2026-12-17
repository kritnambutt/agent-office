import type { ProjectLane, AgentChoice, AgentProvider, ProjectMode, ProjectRole, RoleKind, WorkflowRole } from './protocol.js';

export const MAX_BUILDERS = 8;
export const MAX_VERIFIERS = 2;
export const GOAL_LIMIT = 5000;
export const PLAN_LIMIT = 4000;
export const REPORT_LIMIT = 2000;

export function projectCommand(text: string, mode: ProjectMode) {
  const goal = text.trim();
  const match = /^\/(solo|team|swarm)(?:\s+|$)/i.exec(goal);
  return match ? { mode: match[1].toLowerCase() as ProjectMode, goal: goal.slice(match[0].length) } : { mode, goal };
}

/** Picks a provider from order (then the preferred one) among the installed CLIs, keeping the preferred model and effort on its provider. */
function choose(installed: AgentProvider[], preferred: AgentChoice, order: AgentProvider[]): AgentChoice {
  const provider = [...order, preferred.provider].find((p) => installed.includes(p)) ?? installed[0];
  return provider === preferred.provider ? preferred : { provider };
}

/** Only pick from the office's installed CLIs. Keep the configured model and effort on its provider. */
export function suggestedRoles(mode: ProjectMode, installed: AgentProvider[], preferred: AgentChoice): ProjectRole[] {
  if (!installed.length) return [];
  function pick(role: string, focus: string, ...order: AgentProvider[]): ProjectRole {
    return { role, focus, ...choose(installed, preferred, order) };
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

/** A workflow's roles (or the office's pick for a goal) as a roster of installed CLIs. */
export function rolesFrom(roles: WorkflowRole[], installed: AgentProvider[], preferred: AgentChoice): ProjectRole[] {
  if (!installed.length) return [];
  return roles.map((r) => ({ role: r.role, focus: r.focus, kind: r.kind, ...choose(installed, preferred, r.prefer ?? []) }));
}

/** The part role i plays: the kind it was given, or its place (first plans, last leads, one alone builds). */
export function kindOf(roles: { kind?: RoleKind }[], i: number): RoleKind {
  const given = roles[i]?.kind;
  if (given) return given;
  return roles.length === 1 ? 'build' : i === 0 ? 'plan' : i === roles.length - 1 ? 'lead' : 'build';
}

/** How many roles do the work rather than check it. */
export function doers(roles: { kind?: RoleKind }[]) {
  return roles.filter((_, i) => kindOf(roles, i) !== 'verify').length;
}

export function roleStage(roles: { kind?: RoleKind }[], i: number) {
  const kind = kindOf(roles, i);
  if (kind === 'plan') return 'Plan';
  if (kind === 'lead') return 'Review';
  if (kind === 'verify') return 'Verify';
  return doers(roles) === 1 && roles.filter((_, j) => kindOf(roles, j) === 'build').length === 1 ? 'Solo' : 'Build';
}

/** Whether a roster can run as mode (the office checks the same): one doer for solo, two or three for a team, more for a swarm. */
export function fitsMode(mode: ProjectMode, roles: { kind?: RoleKind }[]) {
  if (!roles.length || roles.filter((_, i) => kindOf(roles, i) === 'verify').length > MAX_VERIFIERS) return false;
  const n = doers(roles);
  return mode === 'solo' ? n === 1 : mode === 'team' ? n >= 2 && n <= 3 : n >= 3 && n <= MAX_BUILDERS + 2;
}

/** A few words on a role's lane on its team's board, when it says more than the worker's status: '' otherwise. */
export function laneNote(step: { lane?: ProjectLane; idle?: number; report?: string }): string {
  if (step.report) return '';
  const mins = Math.round((step.idle ?? 0) / 60_000);
  switch (step.lane) {
    case 'waiting':
      return 'waiting for a mention';
    case 'quiet':
      return `quiet ${mins} min`;
    case 'stalled':
      return 'stopped without a handoff';
    default:
      return '';
  }
}
