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
  return roles.map((r) => ({
    role: r.role,
    focus: r.focus,
    kind: r.kind,
    ...(r.stage ? { stage: r.stage } : {}),
    ...(r.ask ? { ask: true } : {}),
    ...(r.approve ? { approve: true } : {}),
    ...(r.back ? { back: r.back } : {}),
    ...choose(installed, preferred, r.prefer ?? []),
  }));
}

/** The most roles one stage of a stages run can have (the office's workflow.MaxStageRoles). */
export const MAX_STAGE_ROLES = 4;

/** One stage of a stages run: its name, its roles by index, and whether it checks the stage of work before it. */
export interface Stage {
  name: string;
  roles: number[];
  check: boolean;
}

/** Where a NO at stage j goes back to (the office's backTo): the stage its roles name, else the stage of work before a check, or the stage itself for an approval. -1 for none. */
export function backOf(roles: { back?: string }[], stages: Stage[], j: number): number {
  let to = -1;
  for (const i of stages[j].roles) {
    const back = roles[i].back?.trim().toLowerCase();
    const k = back ? stages.findIndex((s) => s.name.toLowerCase() === back) : -1;
    if (k >= 0 && k <= j && (to < 0 || k < to)) to = k;
  }
  if (to >= 0) return to;
  if (!stages[j].check) return j;
  for (let k = j - 1; k >= 0; k--) if (!stages[k].check) return k;
  return -1;
}

/** A stages roster's stages in order: roles next to each other with the same stage work together; a role without one is a stage of its own. */
export function stagesOf(roles: { role: string; stage?: string; kind?: RoleKind }[]): Stage[] {
  const out: Stage[] = [];
  roles.forEach((r, i) => {
    const name = r.stage?.trim() || r.role;
    const last = out.at(-1);
    if (last && last.name.toLowerCase() === name.toLowerCase()) last.roles.push(i);
    else out.push({ name, roles: [i], check: r.kind === 'verify' });
  });
  return out;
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
  if (mode === 'stages') return roles.length > 0 && doers(roles) >= 1;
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

/** The swarm sizes the roster offers: how many workers do the work (a planner, builders and a lead). */
export const SWARM_SIZES = [3, 5, 9] as const;
/** How long a swarm's plan.json may be (the office's project.PlanJSONLimit). */
export const PLAN_JSON_LIMIT = 12000;
/** The budget a run can be given, in US dollars (the office's project.MinBudget and MaxBudget). */
export const MIN_BUDGET = 0.5;
export const MAX_BUDGET = 500;

/**
 * A swarm roster resized to size doers: its planner and lead stay, builders are kept in order or
 * added like the last one (Developer C, D…), and its verifiers stay at the end.
 */
export function sizedSwarm(team: ProjectRole[], size: number): ProjectRole[] {
  const all = team.map((r, i) => ({ ...r, kind: kindOf(team, i) }));
  const plan = all.find((r) => r.kind === 'plan');
  const lead = all.find((r) => r.kind === 'lead');
  const verifiers = all.filter((r) => r.kind === 'verify');
  const builders = all.filter((r) => r.kind === 'build').slice(0, Math.max(1, size - 2));
  const like = builders.at(-1) ?? plan ?? all[0];
  const names = new Set(all.map((r) => r.role));
  for (let letter = 65; builders.length < size - 2 && letter <= 90; letter++) {
    const role = 'Developer ' + String.fromCharCode(letter);
    if (names.has(role)) continue;
    names.add(role);
    builders.push({ ...like, role, focus: '', kind: 'build' });
  }
  return [...(plan ? [plan] : []), ...builders, ...(lead ? [lead] : []), ...verifiers];
}

/** What a run with a budget has spent, in words: '' without one. */
export function budgetNote(run: { budget?: number; spent?: number }): string {
  if (run.budget === undefined) return '';
  return `$${(run.spent ?? 0).toFixed(2)} of $${run.budget.toFixed(2)} spent`;
}

/** A run's helpers, one line each, for the project window: who forked it, its task and whether it
 * handed off. */
export function forkLines(run: { forks?: { by: string; task: string; worker: { name: string }; report?: string }[] }): string[] {
  return (run.forks ?? []).map((f) => `${f.report ? '✓' : '…'} ${f.worker.name} for ${f.by}: ${f.task.length > 120 ? f.task.slice(0, 119) + '…' : f.task}`);
}
