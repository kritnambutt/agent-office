import type { AgentChoice, AgentProvider } from './agents.js';

/** stages: the roles run one stage after another, in the order they're listed (see ProjectRole.stage). */
export type ProjectMode = 'solo' | 'team' | 'swarm' | 'stages';
/** What a role does in a run: plan first, build in parallel, the lead integrates, verifiers check.
 * Left out, it comes from the role's place in the roster (first plans, last leads). */
export type RoleKind = 'plan' | 'build' | 'lead' | 'verify';
export interface ProjectRole extends AgentChoice {
  role: string;
  focus: string;
  kind?: RoleKind;
  /** In a stages run: the stage it belongs to. Roles next to each other with the same stage work at
   * the same time; stages run in the order they're listed. A verify stage checks the stage of work
   * before it and can send it back. Left out, the role is a stage of its own. */
  stage?: string;
  /** In a stages run: it talks with the person in its terminal (asks, waits for answers) before it
   * hands off, as in a "grill me" interview. */
  ask?: boolean;
  /** In a stages run: once its stage has handed off, the run waits for the person to approve it or
   * send it back with notes. */
  approve?: boolean;
  /** In a stages run: the earlier stage a NO goes back to (a check's FAIL, or the person sending an
   * approval back). Left out, a check goes back to the stage of work before it and an approval to
   * its own stage. Every stage from there on runs again. */
  back?: string;
}

export interface ProjectRequest {
  mode: ProjectMode;
  goal: string;
  roles: ProjectRole[];
  /** The workflow the roster came from, by name. */
  workflow?: string;
  /** How many times a verifier's FAIL sends the work back before the run ends (1 to 5; 2 when left out). */
  rounds?: number;
  /** The most the run may spend, in US dollars, summed from its workers' event logs: once it's
   * spent, the run stops and nobody else is hired (0.5 to 500; no cap when left out). */
  budget?: number;
}

/** A swarm's plan: its planner hands it off as plan.json, and the office checks it before the
 * builders are hired. Each builder gets one assignment, and no two assignments share a file. */
export interface ProjectPlan {
  summary: string;
  /** What done looks like, as checks anyone can run or see. */
  criteria: string[];
  assignments: ProjectAssignment[];
}

export interface ProjectAssignment {
  /** A builder's role, as the roster names it. */
  role: string;
  task: string;
  /** The files it may change; another assignment never lists the same one. */
  files: string[];
  tests: string[];
}

export interface ProjectStep extends ProjectRole {
  worker?: { id: string; name: string; branch?: string };
  report?: string;
  /** How many times this role was sent back to fix or re-check. */
  round?: number;
  /** A verifier's last verdict. */
  verdict?: 'pass' | 'fail';
  /** In a stages run: the person approved its stage's handoff. */
  approved?: boolean;
  /** In a stages run: an earlier stage was sent back, so this one does its part again when its turn comes. */
  again?: boolean;
  /**
   * What its worker is doing now, for a team or swarm on a board: working, waiting (for a mention),
   * needs-you (its CLI asks a person), quiet (no event for a long while), stalled (its turn ended
   * without a handoff) or done.
   */
  lane?: ProjectLane;
  /** How long its worker has been idle, in ms, as of the last look. */
  idle?: number;
}

export type ProjectLane = 'working' | 'waiting' | 'needs-you' | 'quiet' | 'stalled' | 'done';

export interface ProjectRun extends ProjectRequest {
  id: string;
  by: string;
  roles: ProjectStep[];
  status: 'running' | 'stopped' | 'done';
  error?: string;
  /** Set when the run ended with a verifier's FAIL still standing. */
  failed?: boolean;
  /** A swarm's plan, once its planner handed off plan.json. */
  plan?: ProjectPlan;
  /** What its workers have spent so far, in US dollars, as of the last look (with a budget). */
  spent?: number;
  /** Helpers its members hired for side tasks with the board's fork tool. */
  forks?: ProjectFork[];
  /** In a stages run: the stage whose handoff waits for the person to approve it or send it back. */
  waiting?: string;
}

/** A helper a team's or swarm's member hired for a side task: its handoff goes on the board for
 * the member who forked it. */
export interface ProjectFork {
  /** The member who forked it, by worker name, and that member's role. */
  by: string;
  role: string;
  task: string;
  worker: { id: string; name: string; branch?: string };
  report?: string;
}

export type ProjectClientMsg =
  | { t: 'project.inspect'; floor: string }
  | { t: 'project.start'; floor: string; request: ProjectRequest }
  | { t: 'project.stop'; floor: string; id: string }
  | { t: 'project.retry'; floor: string; id: string }
  | { t: 'project.report'; floor: string; id: string; worker: string; report: string }
  /** The person's answer to a stage waiting on them: approve it, or send it back with notes. */
  | { t: 'project.approve'; floor: string; id: string; stage: string; notes?: string };

export type ProjectServerMsg =
  | { t: 'project.info'; floor: string; installed: AgentProvider[]; run?: ProjectRun }
  | { t: 'project.run'; floor: string; run: ProjectRun }
  | { t: 'project.error'; floor: string; error: string };
