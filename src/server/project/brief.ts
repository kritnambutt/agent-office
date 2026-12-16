import { GOAL_LIMIT, MAX_BUILDERS, PLAN_LIMIT, REPORT_LIMIT, roleStage } from '../../shared/project.js';
import { isAgentProvider, type AgentProvider, type ProjectRequest, type ProjectRole, type ProjectRun } from '../../shared/protocol.js';
import { validateWorkerEffort, validateWorkerModel } from '../agents.js';

/** Never accept a worker, a branch, reports or a stage from the browser at launch. */
export function readProject(input: ProjectRequest, installed: AgentProvider[]): ProjectRequest | string {
  if (!input || typeof input.goal !== 'string' || !input.goal.trim() || input.goal.length > GOAL_LIMIT || input.goal.includes('\0')) return 'Give the team a goal of up to ' + GOAL_LIMIT + ' characters.';
  const { mode, roles } = input;
  if (!Array.isArray(roles)) return 'Choose a team.';
  const n = roles.length;
  if (!(mode === 'solo' && n === 1 || mode === 'team' && n === 3 || mode === 'swarm' && n >= 4 && n <= MAX_BUILDERS + 2)) return 'Invalid team size or mode.';
  const team: ProjectRole[] = [];
  for (const r of roles) {
    if (!r || typeof r.role !== 'string' || !r.role.trim() || r.role.trim().startsWith('-') || r.role.length > 40 || /[\p{Cc}]/u.test(r.role)) return 'Use a role name of up to 40 characters without a leading dash.';
    const role = r.role.trim();
    if (team.some((s) => s.role.toLowerCase() === role.toLowerCase())) return 'Give each role a different name.';
    if (typeof r.focus !== 'string' || r.focus.length > 240 || r.focus.includes('\0')) return 'Use up to 240 characters for each role’s focus.';
    const { provider, model, effort } = r;
    if (!isAgentProvider(provider) || provider === 'custom' || !installed.includes(provider)) return 'Choose an installed CLI for ' + role + '.';
    const why = validateWorkerModel('agent', provider, model) ?? validateWorkerEffort('agent', provider, effort);
    if (why) return why;
    team.push({ role, focus: r.focus.trim(), provider, model, effort });
  }
  return { mode, goal: input.goal.trim(), roles: team };
}

/** The planner defines the split in the project's own terms. Each builder sees the same contracts. */
export function projectBrief(run: ProjectRun, index: number, git: boolean): string {
  const { roles, goal } = run;
  const stage = roleStage(roles.length, index);
  const role = roles[index];
  const builders = roles.slice(1, -1);
  const parts = [
    role.role + ' · ' + goal,
    'Your focus is ' + (role.focus || role.role) + ' Follow the project instructions. Reply in the language of the goal.',
    'Agent Office manages all hiring and handoffs. Do not hire other workers, send them home or delegate outside this roster.',
  ];
  if (stage === 'Solo') {
    parts.push('Scope the goal, do the work yourself, run checks and summarize changes, evidence and open questions.');
  } else {
    parts.push('Build assignments (one per person)\n' + builders.map((r) => '- ' + r.role + ' — ' + r.focus).join('\n'));
    if (stage === 'Plan') {
      parts.push('Inspect the project without editing. Scope the requested work, define acceptance criteria and give each builder above a concrete assignment by name. Specify disjoint files, interfaces, dependencies and tests. Resolve overlaps before handing off.');
    } else {
      parts.push('Plan from ' + roles[0].role + '\n' + roles[0].report);
      if (stage === 'Build') {
        parts.push('Implement only the assignment for ' + role.role + '. Run relevant checks. ' +
          (git ? 'Work in your own worktree. Commit your changes on your own branch and report the commit SHA so the lead can integrate it.' :
            'This folder is shared. Touch only your assigned files and preserve others’ work.') +
          ' Report files, checks, results and blockers.');
      } else {
        for (const r of builders) parts.push(r.role + ' (' + (r.worker?.branch ?? 'shared folder') + ')\n' + r.report);
        parts.push('Review all contributions against the plan. ' +
          (git ? 'Inspect the local branches and integrate the relevant commits into your own worktree. Leave the other branches and the main checkout intact. ' : '') +
          'Run the combined checks. Summarize the result, test evidence and any outstanding risks. Do not claim completion for missing work.');
      }
    }
  }
  parts.push('When ready, you MUST run the following shell command once to hand off. Replace the example with your actual ' +
    (stage === 'Plan' ? 'plan' : 'report') + ' (up to ' + (stage === 'Plan' ? PLAN_LIMIT : REPORT_LIMIT) + ' characters). A chat reply alone will not advance the project.\n' +
    "office-project <<'OFFICE_REPORT'\nYour handoff here\nOFFICE_REPORT");
  return parts.join('\n\n');
}
