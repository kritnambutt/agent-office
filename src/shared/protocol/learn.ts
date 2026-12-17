import type { WorkflowScope } from './workflows.js';

/**
 * A mistake the office keeps so it isn't made again: a checker's FAIL, a run that ended still
 * failing, or a note someone wrote down. Its lesson goes into the briefs of later runs of the same
 * workflow, and the cases are what a skill is rewritten from and judged against.
 */
export interface LearnCase {
  id: string;
  at: number;
  kind: 'verify-fail' | 'run-failed' | 'note';
  goal: string;
  /** The workflow the run came from, when it did. */
  workflow?: string;
  /** Who it was: the checker that failed it, or who wrote the note. */
  by: string;
  /** What was said, cut short. */
  report: string;
  /** One line to remember, written when the case came in. */
  lesson: string;
  dismissed?: boolean;
}

/** How a candidate did against the live version, judged on the floor's cases. */
export interface LearnEval {
  at: number;
  cases: number;
  /** Cases where the candidate would more likely have prevented the mistake, where the live one would, and neither. */
  wins: number;
  losses: number;
  ties: number;
  verdict: 'better' | 'worse' | 'same';
  notes: string[];
}

/** One version of a skill's SKILL.md that the office wrote or kept. */
export interface SkillVersion {
  n: number;
  at: number;
  by: string;
  /** What changed, in a line. */
  note: string;
  /**
   * live: what workers get now. trial: live, but on trial (Keep or Undo). candidate: written but not
   * live, waiting for its eval or a person. old: what was live before.
   */
  status: 'live' | 'trial' | 'candidate' | 'old';
  eval?: LearnEval;
}

export interface LearnSkill {
  name: string;
  description: string;
  /** Where its live SKILL.md is: built-in (only revised into the machine's), machine or floor. */
  from: 'built-in' | 'machine' | 'floor';
  versions: SkillVersion[];
}

export interface LearnState {
  cases: LearnCase[];
  /** The skills that can be revised: the machine's (with the built-in ones), then the floor's. */
  machine: LearnSkill[];
  floor: LearnSkill[];
  /** What the office is working on now, like "Rewriting team-board", if anything. */
  busy?: string;
}

export type LearnClientMsg =
  | { t: 'learn.get'; floor: string }
  | { t: 'learn.note'; floor: string; text: string; workflow?: string }
  | { t: 'learn.dismiss'; floor: string; id: string }
  /** trial: write it and make it live now, on trial. eval: write it, judge it on the cases, and make it live only if it's better. */
  | { t: 'learn.revise'; floor: string; scope: WorkflowScope; skill: string; mode: 'trial' | 'eval' }
  /** Make version n live (Keep a trial, take a candidate, or go back to an old one). */
  | { t: 'learn.use'; floor: string; scope: WorkflowScope; skill: string; n: number };

export type LearnServerMsg =
  | { t: 'learn.state'; floor: string; state: LearnState }
  | { t: 'learn.error'; floor: string; error: string };
