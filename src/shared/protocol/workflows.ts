import type { AgentProvider } from './agents.js';
import type { ProjectMode, RoleKind } from './project.js';

/** One role a workflow hires: who it is, what it looks at, and which CLIs suit it best. */
export interface WorkflowRole {
  role: string;
  focus: string;
  kind: RoleKind;
  /** CLIs to try first, in order; the office's own agent when none of them is installed. */
  prefer?: AgentProvider[];
  /** For a stages workflow: the stage it belongs to, talks with the person, waits for their OK (see ProjectRole). */
  stage?: string;
  ask?: boolean;
  approve?: boolean;
  back?: string;
}

/** A way of working on one kind of job, as the user (or the office) wrote it down. */
export interface Workflow {
  /** Short and unique: letters, digits and dashes. */
  name: string;
  label: string;
  about: string;
  /** Words in a goal that point to this workflow, in any language. */
  keywords: string[];
  /** solo: one worker carries the whole job, so no context is lost between hands. stages: the roles
   * run stage by stage, in the order they're listed. */
  shape: ProjectMode;
  roles: WorkflowRole[];
  /** How many times a verifier can send the work back. */
  rounds?: number;
  /** Lines every worker in it is told, after its brief: how to think about this kind of job. */
  guidance?: string;
  /** Where it was written; only machine and floor ones can be changed. */
  source?: 'built-in' | 'machine' | 'floor';
}

/** The office's pick for a goal: a workflow, solo or a swarm, the roles, and why. */
export interface WorkflowPick {
  workflow: string;
  mode: ProjectMode;
  roles: WorkflowRole[];
  rounds: number;
  why: string;
  /** Set when a small model wrote the roster for this goal, not a saved workflow. */
  drafted?: boolean;
}

export type WorkflowScope = 'machine' | 'floor';

export type WorkflowClientMsg =
  | { t: 'workflow.list'; floor: string }
  /** workflow: use this one rather than the one the goal's words point to. */
  | { t: 'workflow.suggest'; floor: string; goal: string; draft?: boolean; workflow?: string }
  | { t: 'workflow.save'; floor: string; scope: WorkflowScope; workflow: Workflow }
  | { t: 'workflow.delete'; floor: string; scope: WorkflowScope; name: string }
  /** Ask a model to write a workflow for what ask describes, or to change workflow as ask says. Nothing is saved. */
  | { t: 'workflow.design'; floor: string; ask: string; workflow?: Workflow };

export type WorkflowServerMsg =
  | { t: 'workflow.list'; floor: string; workflows: Workflow[] }
  | { t: 'workflow.suggest'; floor: string; goal: string; pick: WorkflowPick }
  | { t: 'workflow.error'; floor: string; error: string }
  /** What workflow.design wrote, with a line on what it made or changed. */
  | { t: 'workflow.design'; floor: string; workflow: Workflow; why: string };
